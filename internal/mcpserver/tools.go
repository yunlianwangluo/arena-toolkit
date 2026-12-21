package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gamearena/arena-toolkit/internal/aarfetch"
	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/assetsync"
	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/client"
	"github.com/gamearena/arena-toolkit/internal/godotenv"
	"github.com/gamearena/arena-toolkit/internal/jobs"
	"github.com/gamearena/arena-toolkit/internal/localbuild"
	"github.com/gamearena/arena-toolkit/internal/localcheck"
	"github.com/gamearena/arena-toolkit/internal/orientation"
	"github.com/gamearena/arena-toolkit/internal/scaffold"
	"github.com/gamearena/arena-toolkit/internal/touchscreen"
)

// Server 工具分发器。Root 为缺省工程根（MCP Server 工作目录），工具参数可覆盖。
type Server struct {
	Client *client.Client
	Sync   *assetsync.Service
	AAR    *aarfetch.Service
	Root   string
	// LaunchPreview 拉起本机试玩程序（可注入以便测试）；为 nil 时直接执行产物文件。
	LaunchPreview func(path string) (*exec.Cmd, error)

	mu         sync.Mutex
	jobsByRoot map[string]*jobs.Manager
	previews   map[string]*previewSession
	tools      map[string]func(map[string]any) (any, error)
}

// previewSession 一次试玩会话的托管对象：web 模式持有 HTTP 服务，native 模式持有子进程。
type previewSession struct {
	server *http.Server
	cmd    *exec.Cmd
}

func (p *previewSession) stop() {
	if p.server != nil {
		_ = p.server.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	}
}

// NewServer 按环境变量构造（云端地址/Key 见 client.NewFromEnv）。
func NewServer(root string) (*Server, error) {
	if root == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		root = cwd
	}
	cl := client.NewFromEnv()
	s := &Server{
		Client:     cl,
		Sync:       &assetsync.Service{Client: cl, Root: root},
		AAR:        &aarfetch.Service{Client: cl},
		Root:       root,
		jobsByRoot: map[string]*jobs.Manager{},
		previews:   map[string]*previewSession{},
	}
	s.tools = map[string]func(map[string]any) (any, error){
		"arena.route":            s.toolRoute,
		"arena.hardware_init":    s.toolHardwareInit,
		"arena.share_model":      s.toolShareModel,
		"arena.rules":            s.toolRules,
		"arena.init":             s.toolInit,
		"arena.spec_get":         s.toolSpecGet,
		"arena.spec_push":        s.toolSpecPush,
		"arena.resources_derive": s.toolResourcesDerive,
		"arena.resources_get":    s.toolResourcesGet,
		"arena.resources_push":   s.toolResourcesPush,
		"arena.assets_models":    s.toolAssetsModels,
		"arena.assets_generate":  s.toolAssetsGenerate,
		"arena.assets_status":    s.toolJobsStatus,
		"arena.assets_pull":      s.toolAssetsPull,
		"arena.assets_push":      s.toolAssetsPush,
		"arena.assets_upload":    s.toolAssetsUpload,
		"arena.assets_sfx_find":  s.toolAssetsSfxFind,
		"arena.check":            s.toolCheck,
		"arena.jobs_status":      s.toolJobsStatus,
		"arena.build":            s.toolBuild,
		"arena.preview":          s.toolPreview,
		"arena.preview_stop":     s.toolPreviewStop,
		"arena.aar_fetch":        s.toolAARFetch,
		"arena.share_web":        s.toolShareWeb,
		"arena.update":           s.toolUpdate,
	}
	return s, nil
}

// CallTool 供 CLI（cmd/arena）与 MCP 共用同一分发。
func (s *Server) CallTool(name string, args map[string]any) (any, error) {
	handler, ok := s.tools[name]
	if !ok {
		return nil, apierr.Invalid("unknown tool: " + name)
	}
	if args == nil {
		args = map[string]any{}
	}
	return handler(args)
}

func (s *Server) jobsFor(root string) (*jobs.Manager, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.jobsByRoot[root]; ok {
		return m, nil
	}
	m, err := jobs.NewManager(filepath.Join(root, ".game-arena", "jobs"))
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "init jobs store failed")
	}
	s.jobsByRoot[root] = m
	return m, nil
}

func (s *Server) rootFrom(args map[string]any) string {
	if v := argString(args, "project_root"); v != "" {
		return v
	}
	return s.Root
}

func (s *Server) syncFor(root string) *assetsync.Service {
	if root == s.Root {
		return s.Sync
	}
	return &assetsync.Service{Client: s.Client, Root: root}
}

// projectIDFrom 优先取参数，其次本地同步状态。
func (s *Server) projectIDFrom(root string, args map[string]any) (string, error) {
	if v := argString(args, "project_id"); v != "" {
		return v, nil
	}
	state, err := s.syncFor(root).LoadState()
	if err == nil && state.ProjectID != "" {
		return state.ProjectID, nil
	}
	return "", apierr.Invalid("缺少 project_id（参数或 .game-arena/sync-state.json）")
}

func argString(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return strings.TrimSpace(v)
}

func argBool(args map[string]any, key string, def bool) bool {
	if v, ok := args[key].(bool); ok {
		return v
	}
	return def
}

func argInt(args map[string]any, key string, def int) int {
	switch v := args[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return def
}

func argStringList(args map[string]any, key string) []string {
	if list, ok := args[key].([]string); ok {
		return list
	}
	raw, _ := args[key].([]any)
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// --- 工具实现 ---

func (s *Server) toolRules(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	result, err := s.syncFor(root).Rules(context.Background(), argBool(args, "refresh", false))
	if err != nil {
		return nil, err
	}
	var bundle map[string]any
	if err := json.Unmarshal(result.Bundle, &bundle); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUpstreamFailure, "decode rules bundle failed")
	}
	bundle["fetched_at"] = result.FetchedAt.Format(time.RFC3339)
	bundle["stale"] = result.Stale
	bundle["cache_path"] = ".game-arena/rules.json"
	return bundle, nil
}

func (s *Server) toolInit(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	name := argString(args, "name")
	templateName := argString(args, "template")
	localSerial := argBool(args, "local_serial", true)
	cloudTunnel := argBool(args, "cloud_tunnel", true)
	if modules, ok := args["modules"].(map[string]any); ok {
		if v, ok := modules["local_serial"].(bool); ok {
			localSerial = v
		}
		if v, ok := modules["cloud_tunnel"].(bool); ok {
			cloudTunnel = v
		}
	}
	// 有模板名时用规则束校验其存在且已开放（拉取失败仅警告，不阻断本地脚手架）。
	var warnings []string
	if templateName != "" {
		if result, err := s.syncFor(root).Rules(context.Background(), false); err == nil {
			var bundle struct {
				Templates []struct {
					Name    string `json:"name"`
					Enabled bool   `json:"enabled"`
				} `json:"templates"`
			}
			if json.Unmarshal(result.Bundle, &bundle) == nil {
				found := false
				for _, t := range bundle.Templates {
					if t.Name == templateName {
						found = true
						if !t.Enabled {
							return nil, apierr.Invalid("模板未开放: " + templateName)
						}
					}
				}
				if !found {
					return nil, apierr.Invalid("模板不在规则束中: " + templateName)
				}
			}
		} else {
			warnings = append(warnings, "规则束拉取失败，模板未经校验")
		}
	}

	// 产品线硬参数：默认 A线，B线直接拒绝并指引附录 A（不走 Godot 脚手架）。
	productValue, productErr := resolveProductType(root, args)
	if productErr != nil {
		return nil, productErr
	}

	// 屏幕方向硬参数：显式入参优先，其次本地规格，最后按模板名推断，缺省横屏并告警。
	// 这里不静默默认：缺省时把“须先与用户确认横竖屏”写进 warnings，Agent 必须补确认后再同步规格。
	orientationValue, orientationWarnings, orientationErr := s.resolveOrientation(root, args, templateName)
	if orientationErr != nil {
		return nil, orientationErr
	}
	warnings = append(warnings, orientationWarnings...)

	// 串口/触屏/后台入口硬参数：显式 > 本地规格 > 兜底+告警；触屏+5click 直接拒绝。
	serialCfg, serialWarnings, serialErr := s.resolveSerialHardParams(root, args, localSerial)
	if serialErr != nil {
		return nil, serialErr
	}
	warnings = append(warnings, serialWarnings...)
	touchValue, backendValue, touchWarnings, touchErr := s.resolveTouchHardParams(root, args)
	if touchErr != nil {
		return nil, touchErr
	}
	warnings = append(warnings, touchWarnings...)

	projectID := argString(args, "project_id")
	if projectID == "" {
		godotVersion := godotenv.Discover().Version
		id, err := s.Client.CreateProject(context.Background(), firstNonEmpty(name, "未命名街机项目"), godotVersion)
		if err == nil {
			projectID = id
		} else {
			warnings = append(warnings, "云端项目登记失败（离线先建本地工程）: "+err.Error())
		}
	}

	result, err := scaffold.Write(scaffold.Options{
		Root: root, ProjectName: name, LocalSerial: localSerial, CloudTunnel: cloudTunnel, Orientation: orientationValue,
		ProductType: productValue, Touchscreen: touchValue, BackendEntry: backendValue, Serial: serialCfg,
	})
	if err != nil {
		return nil, err
	}
	result.Warnings = append(result.Warnings, warnings...)
	if projectID != "" {
		// root 与 Server.Root 可能不同，状态写到目标工程；读取失败只告警，不以空状态覆盖已有文件。
		syncSvc := s.syncFor(root)
		if state, err := syncSvc.LoadState(); err != nil {
			result.Warnings = append(result.Warnings, "sync-state 读取失败: "+err.Error())
		} else {
			state.ProjectID = projectID
			// 通过 sync 服务落盘状态（saveState 未导出，借 PullSpec 前的最小写：直接写文件）。
			if err := saveSyncState(root, state); err != nil {
				result.Warnings = append(result.Warnings, "sync-state 写入失败: "+err.Error())
			}
		}
	}
	out := map[string]any{
		"project_id":       projectID,
		"project_root":     result.Root,
		"files":            result.Files,
		"git_initialized":  result.GitInitialized,
		"orientation":      result.Orientation,
		"product_type":     result.ProductType,
		"touchscreen":      result.Touchscreen,
		"backend_entry":    result.BackendEntry,
		"serial_port":      result.SerialPort,
		"serial_baud_rate": result.SerialBaudRate,
		"environment":      result.Environment,
	}
	if len(result.Warnings) > 0 {
		out["warnings"] = result.Warnings
	}
	return out, nil
}

// resolveOrientation 解析屏幕方向硬参数（显式 > 本地规格 > 模板推断 > 横屏兜底）。
// 兜底与推断都记 warnings，要求 Agent 补用户确认后同步规格，不静默当已确认用。
func (s *Server) resolveOrientation(root string, args map[string]any, templateName string) (string, []string, error) {
	explicit := firstNonEmpty(argString(args, "orientation"), argString(args, "presentation_orientation"))
	if explicit != "" {
		normalized, err := orientation.Normalize(explicit)
		if err != nil {
			return "", nil, apierr.Invalid(err.Error())
		}
		return normalized, nil, nil
	}
	if env, err := s.syncFor(root).LoadSpec(); err == nil && env.Spec != nil {
		specOrientation, err := orientation.ParseSpecOrientation(env.Spec)
		if err != nil {
			return "", nil, apierr.Invalid(err.Error())
		}
		if specOrientation != "" {
			return specOrientation, nil, nil
		}
	}
	if inferred := orientation.FromTemplate(templateName); inferred != "" {
		return inferred, []string{
			"未显式传入 orientation，已按模板名推断为" + inferred + "，请先与用户确认横竖屏并同步规格",
		}, nil
	}
	return orientation.Landscape, []string{
		"未确认屏幕方向，已按横屏（1280x720）兜底生成工程；请先与用户确认横竖屏，再按确认值 spec_push 同步规格并 arena.check 复核",
	}, nil
}

// resolveProductType 解析产品线硬参数（显式 > 本地规格 > 缺省 A线）。
// B线直接拒绝：B线不生成 Godot 工程，必须按 SKILL 附录 A 一步步定 MCU/显示/IO 后才开发固件。
func resolveProductType(root string, args map[string]any) (string, error) {
	_ = root // 规格回退待 spec 字段落齐后接入；当前仅显式入参生效，避免与规格哈希耦合
	explicit := firstNonEmpty(argString(args, "product_type"), argString(args, "producttype"))
	if explicit == "" {
		return touchscreen.ProductAndroidMCU, nil
	}
	normalized, err := touchscreen.NormalizeProductType(explicit)
	if err != nil {
		return "", apierr.Invalid(err.Error())
	}
	if normalized == touchscreen.ProductPureMCU {
		return "", apierr.Invalid("纯 MCU 产品线（B线）不走 arena.init：请按 SKILL 附录 A 先定 MCU 型号/厂家与开发环境、显示与驱动类型、IO 映射表，定稿后再开发固件；本工具只脚手化 Android+MCU（A线）Godot 工程")
	}
	return normalized, nil
}

// resolveSerialHardParams 解析串口端口/波特率硬参数（显式 > 本地规格 > 默认兜底+告警）。
// 未启用串口时直接跳过（不告警，保持云隧道独立）；启用串口时缺省用脚手架默认值并告警，Agent 必须补确认。
func (s *Server) resolveSerialHardParams(root string, args map[string]any, localSerial bool) (map[string]any, []string, error) {
	if !localSerial {
		return nil, nil, nil
	}
	port := argString(args, "serial_port")
	baud := argInt(args, "serial_baud_rate", 0)
	var specPort string
	var specBaud int
	if env, err := s.syncFor(root).LoadSpec(); err == nil && env.Spec != nil {
		specPort, specBaud = parseSpecSerial(env.Spec)
	}
	if port == "" {
		port = specPort
	}
	if baud == 0 {
		baud = specBaud
	}
	if port == "" || baud == 0 {
		return nil, []string{
			"未确认串口端口/波特率，已按默认值 ttyS0/115200 兜底生成工程；请先与用户确认真实硬件值，再按确认值覆盖本地配置并真机联通验证（默认值只为无硬件开发兜底，不得当真机交付值）",
		}, nil
	}
	return map[string]any{"port": port, "baud_rate": baud}, nil, nil
}

// resolveTouchHardParams 解析触屏/后台入口硬参数（显式 > 本地规格 > 非触屏兜底+告警）。
// 触屏与 5click 组合直接拒绝；触屏未选入口时告警要求补选长按PIN等四选一。
func (s *Server) resolveTouchHardParams(root string, args map[string]any) (string, string, []string, error) {
	touchRaw := argString(args, "touchscreen")
	backendRaw := argString(args, "backend_entry")
	var specTouch, specBackend string
	if env, err := s.syncFor(root).LoadSpec(); err == nil && env.Spec != nil {
		var err2 error
		specTouch, err2 = touchscreen.ParseSpecTouchscreen(env.Spec)
		if err2 != nil {
			return "", "", nil, apierr.Invalid(err2.Error())
		}
		specBackend, err2 = touchscreen.ParseSpecBackendEntry(env.Spec)
		if err2 != nil {
			return "", "", nil, apierr.Invalid(err2.Error())
		}
	}
	if touchRaw == "" {
		touchRaw = specTouch
	}
	if backendRaw == "" {
		backendRaw = specBackend
	}
	touch, err := touchscreen.NormalizeTouch(touchRaw)
	if err != nil {
		return "", "", nil, apierr.Invalid(err.Error())
	}
	backend, err := touchscreen.NormalizeBackendEntry(backendRaw)
	if err != nil {
		return "", "", nil, apierr.Invalid(err.Error())
	}
	if err := touchscreen.ValidateCombo(touch, backend); err != nil {
		return "", "", nil, apierr.Invalid(err.Error())
	}
	var warns []string
	if touch == "" {
		warns = append(warns, "未确认是否触屏，已按非触屏兜底生成工程（默认后台入口为连续点击5次）；请先与用户确认触屏，再按确认值同步规格")
	} else if touch == touchscreen.Touch && backend == "" {
		warns = append(warns, "触屏设备未确认后台入口：禁止用连续点击5次，请先与用户确认长按+PIN/物理键组合/MCU按钮/菜单连击四选一，并写入规格 hardware.backend_entry")
	}
	return touch, backend, warns, nil
}

// parseSpecSerial 从规格 hardware.serial 取端口/波特率（平铺与嵌套兼容）。
func parseSpecSerial(spec map[string]any) (string, int) {
	port := ""
	baud := 0
	if v, ok := spec["hardware.serial.port"].(string); ok {
		port = v
	}
	if v, ok := spec["hardware.serial.baud_rate"].(float64); ok {
		baud = int(v)
	}
	hardware, _ := spec["hardware"].(map[string]any)
	if hardware != nil {
		serial, _ := hardware["serial"].(map[string]any)
		if serial != nil {
			if port == "" {
				if v, ok := serial["port"].(string); ok {
					port = v
				}
			}
			if baud == 0 {
				if v, ok := serial["baud_rate"].(float64); ok {
					baud = int(v)
				}
			}
		}
		if port == "" {
			if v, ok := hardware["port"].(string); ok {
				port = v
			}
		}
	}
	// 串口顶层平铺兼容（与 hardware.serial 同形）
	if port == "" {
		if v, ok := spec["serial.port"].(string); ok {
			port = v
		}
	}
	if baud == 0 {
		if v, ok := spec["serial.baud_rate"].(float64); ok {
			baud = int(v)
		}
	}
	return port, baud
}

// commitCheckpoint 提交本地 git 检查点；失败记到 stderr 并继续（stdio 模式下 stdout 是协议通道不可写）。
// 检查点只是本地工程的保险，不让它的失败否定已成功的工具结果，但也不静默吞掉。
func commitCheckpoint(root, message string) {
	if err := scaffold.CommitCheckpoint(root, message); err != nil {
		fmt.Fprintf(os.Stderr, "arena-toolkit: checkpoint failed: %v\n", err)
	}
}

func saveSyncState(root string, state assetsync.SyncState) error {
	state.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(root, ".game-arena", "sync-state.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func (s *Server) toolSpecGet(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	return s.syncFor(root).PullSpec(context.Background(), projectID)
}

func (s *Server) toolSpecPush(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	env, err := s.syncFor(root).PushSpec(context.Background(), projectID)
	if err != nil {
		return nil, err
	}
	// 同步成功后按新规格重生成设备配置（若硬件段存在）。
	writeConfigsFromSpec(root, env.Spec)
	commitCheckpoint(root, fmt.Sprintf("arena: spec sync v%d", env.SpecVersion))
	return env, nil
}

func writeConfigsFromSpec(root string, spec map[string]any) {
	// 硬件分支规格不含游戏设备配置：非 Godot 工程或带硬件分支标记时不写 scripts/ 配置。
	if _, err := os.Stat(filepath.Join(root, "project.godot")); err != nil {
		return
	}
	if branch, _ := spec["branch"].(string); strings.TrimSpace(branch) == "arcade_hardware" {
		return
	}
	hardware, _ := spec["hardware"].(map[string]any)
	if hardware == nil {
		return
	}
	serial, _ := hardware["serial"].(map[string]any)
	tunnel, _ := hardware["cloud_tunnel"].(map[string]any)
	_ = scaffold.WriteSerialConfigs(root, serial, tunnel)
}

func (s *Server) toolResourcesDerive(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	return s.syncFor(root).DeriveResources(context.Background(), projectID)
}

func (s *Server) toolResourcesGet(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	return s.syncFor(root).PullResources(context.Background(), projectID)
}

func (s *Server) toolResourcesPush(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	env, err := s.syncFor(root).PushResources(context.Background(), projectID)
	if err != nil {
		return nil, err
	}
	commitCheckpoint(root, fmt.Sprintf("arena: resources sync spec v%d", env.SpecVersion))
	return env, nil
}

func (s *Server) toolAssetsPull(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	items, err := s.syncFor(root).PullAssets(context.Background(), projectID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "manifest_hash": manifestHash(items)}, nil
}

func manifestHash(items []assetsync.ManifestItem) string {
	hash, _ := canonical.HashValue(items)
	return hash
}

func (s *Server) toolAssetsPush(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	projectID, err := s.projectIDFrom(root, args)
	if err != nil {
		return nil, err
	}
	rawItems, _ := args["items"].([]any)
	pushes := make([]assetsync.PushItem, 0, len(rawItems))
	for _, raw := range rawItems {
		item, _ := raw.(map[string]any)
		if item == nil {
			continue
		}
		pushes = append(pushes, assetsync.PushItem{
			Role:         stringValue(item["role"]),
			Filename:     stringValue(item["filename"]),
			SourceURL:    stringValue(item["source_url"]),
			License:      stringValue(item["license"]),
			DownloadedAt: stringValue(item["downloaded_at"]),
			DurationMS:   argInt(item, "duration_ms", 0),
		})
	}
	env, err := s.syncFor(root).PushAssets(context.Background(), projectID, pushes)
	if err != nil {
		return nil, err
	}
	commitCheckpoint(root, "arena: assets pushed")
	return env, nil
}

// toolAssetsUpload 把本地素材字节传到后台成为正式资产，返回 asset_id 供后处理任务引用。
func (s *Server) toolAssetsUpload(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	relPath := argString(args, "path")
	if relPath == "" {
		return nil, apierr.Invalid("path is required（工程 assets/ 下相对路径）")
	}
	uploaded, err := s.syncFor(root).UploadAsset(context.Background(), relPath, argString(args, "name"), argString(args, "type"))
	if err != nil {
		return nil, err
	}
	return uploaded, nil
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

func (s *Server) toolAssetsSfxFind(args map[string]any) (any, error) {
	purpose := firstNonEmpty(argString(args, "purpose"), "短音效")
	style := firstNonEmpty(argString(args, "style"), "（不限）")
	maxSeconds := argInt(args, "max_seconds", 2)
	text := fmt.Sprintf(`按「用途=%s、风格=%s、时长≤%d 秒」联网搜索现成短音效：
1. 优先 CC0 / Public Domain / 可商用（免版税）来源，禁止不明打包站与未授权搬运；
2. 下载后放入工程 assets/，用 arena.assets_push 登记：params 必须留 source_url（来源页）、license（许可证标识）、downloaded_at（下载时间），音频时长填 duration_ms；
3. 登记后用 arena.check 复核（license 缺失会警告、云端确认会被拒绝）；
4. 搜不到再手动上传自有录音；实在不行才考虑云端短片段或 Godot 合成占位（AudioStreamGenerator）。`, purpose, style, maxSeconds)
	return map[string]any{"guidance": text}, nil
}

func (s *Server) toolCheck(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	manager, err := s.jobsFor(root)
	if err != nil {
		return nil, err
	}
	jobID, err := manager.Start("arena.check", func(ctx context.Context, progress jobs.ProgressFunc, _ func(string)) (json.RawMessage, error) {
		progress(10)
		bin := godotenv.Discover().Path
		runner := localcheck.New(bin)
		checks := runner.Run(ctx, root)
		progress(90)
		passed := localcheck.AllPassed(checks)
		if passed {
			commitCheckpoint(root, "arena: check passed")
		}
		progress(100)
		out, _ := json.Marshal(map[string]any{"checks": checks, "passed": passed})
		return out, nil
	})
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "start check job failed")
	}
	return map[string]any{"job_id": jobID}, nil
}

func (s *Server) toolJobsStatus(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	manager, err := s.jobsFor(root)
	if err != nil {
		return nil, err
	}
	jobID := argString(args, "job_id")
	job, err := manager.Get(jobID)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(job)
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "encode job failed")
	}
	var view map[string]any
	if err := json.Unmarshal(data, &view); err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "decode job failed")
	}
	return view, nil
}

func (s *Server) toolBuild(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	manager, err := s.jobsFor(root)
	if err != nil {
		return nil, err
	}
	targets := argStringList(args, "targets")
	if len(targets) == 0 {
		targets = []string{"web", "android", "arcade"}
	}
	syncSvc := s.syncFor(root)
	jobID, err := manager.Start("arena.build", func(ctx context.Context, progress jobs.ProgressFunc, _ func(string)) (json.RawMessage, error) {
		progress(5)
		bin := godotenv.Discover().Path
		checks := localcheck.New(bin).Run(ctx, root)
		if !localcheck.AllPassed(checks) {
			return nil, apierr.Invalid("构建前 check 未通过").WithDetails(map[string]any{"checks": checks})
		}
		progress(15)
		exporter := &localbuild.Exporter{GodotBin: bin}
		outDir := filepath.Join(root, ".game-arena", "build")
		results := []localbuild.Result{}
		for i, target := range targets {
			result, err := exporter.Export(ctx, root, target, filepath.Join(outDir, target))
			if err != nil {
				return nil, err
			}
			results = append(results, result)
			progress(15 + 70*(i+1)/len(targets))
		}
		if err := s.freezeHardwareManifest(ctx, root, syncSvc); err != nil {
			return nil, err
		}
		receipt, err := s.buildReceipt(ctx, root, syncSvc, checks, results)
		if err != nil {
			return nil, err
		}
		progress(95)
		commitCheckpoint(root, "arena: build "+receipt.ReceiptID)
		progress(100)
		out, _ := json.Marshal(map[string]any{
			"artifacts": results,
			"receipt":   receipt,
		})
		return out, nil
	})
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "start build job failed")
	}
	return map[string]any{"job_id": jobID}, nil
}

// buildReceiptData 构建凭证（本地权威记录，回传登记见 PostBuildReceipt）。
type buildReceiptData struct {
	ReceiptID            string              `json:"receipt_id"`
	ProjectID            string              `json:"project_id"`
	SpecVersion          int                 `json:"spec_version"`
	TreeHash             string              `json:"tree_hash"`
	CheckPassed          int                 `json:"check_passed"`
	CheckTotal           int                 `json:"check_total"`
	HardwareManifestHash string              `json:"hardware_manifest_hash"`
	Targets              []localbuild.Result `json:"targets"`
	BuiltAt              time.Time           `json:"built_at"`
	Uploaded             bool                `json:"uploaded"`
	CloudReceiptID       string              `json:"cloud_receipt_id,omitempty"`
}

func (s *Server) buildReceipt(ctx context.Context, root string, syncSvc *assetsync.Service, checks []localcheck.Check, results []localbuild.Result) (buildReceiptData, error) {
	state, err := syncSvc.LoadState()
	if err != nil {
		return buildReceiptData{}, err
	}
	treeHash, err := localbuild.HashProjectTree(root)
	if err != nil {
		return buildReceiptData{}, apierr.Wrap(err, apierr.CodeUnavailable, "hash project tree failed")
	}
	passed := 0
	for _, c := range checks {
		if c.Passed {
			passed++
		}
	}
	manifestHash := ""
	if hash, err := canonical.HashFile(filepath.Join(root, ".game-arena", "hardware.json")); err == nil {
		manifestHash = hash
	}
	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	receipt := buildReceiptData{
		ReceiptID:            "rcpt-" + hex.EncodeToString(idBytes),
		ProjectID:            state.ProjectID,
		SpecVersion:          state.SpecVersion,
		TreeHash:             treeHash,
		CheckPassed:          passed,
		CheckTotal:           len(checks),
		HardwareManifestHash: manifestHash,
		Targets:              results,
		BuiltAt:              time.Now(),
	}
	receiptsDir := filepath.Join(root, ".game-arena", "receipts")
	if err := os.MkdirAll(receiptsDir, 0o755); err == nil {
		data, _ := json.MarshalIndent(receipt, "", "  ")
		_ = os.WriteFile(filepath.Join(receiptsDir, receipt.ReceiptID+".json"), data, 0o644)
	}
	if state.ProjectID != "" {
		if cloudID, uploaded, err := s.Client.PostBuildReceipt(ctx, receipt); err == nil && uploaded {
			receipt.Uploaded = true
			receipt.CloudReceiptID = cloudID
		}
	}
	return receipt, nil
}

// toolAssetsModels 返回某能力当前可用的模型类型（仅类型标签，不返回具体 provider/model）。
func (s *Server) toolAssetsModels(args map[string]any) (any, error) {
	capability := argString(args, "capability")
	if capability == "" {
		return nil, apierr.Invalid("capability is required")
	}
	options, err := s.Client.ListAssetModels(context.Background(), capability)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0)
	seen := map[string]bool{}
	for _, option := range options {
		modelType := strings.TrimSpace(option.ModelType)
		if modelType == "" || seen[modelType] {
			continue
		}
		seen[modelType] = true
		items = append(items, map[string]any{"model_type": modelType})
	}
	return map[string]any{"capability": capability, "items": items}, nil
}

func (s *Server) toolAssetsGenerate(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	manager, err := s.jobsFor(root)
	if err != nil {
		return nil, err
	}
	capability := argString(args, "capability")
	if capability == "" {
		return nil, apierr.Invalid("capability is required")
	}
	input, _ := args["input"].(map[string]any)
	payload := map[string]any{"capability": capability, "input": input}
	if v := argString(args, "provider"); v != "" {
		payload["provider"] = v
	}
	if v := argString(args, "model"); v != "" {
		payload["model"] = v
	}
	if v := argString(args, "model_type"); v != "" {
		payload["model_type"] = v
	}
	budgetMinutes := argInt(args, "timeout_minutes", 30)
	if budgetMinutes <= 0 {
		budgetMinutes = 30
	}
	jobID, err := manager.Start("arena.assets_generate", func(ctx context.Context, progress jobs.ProgressFunc, setCloud func(string)) (json.RawMessage, error) {
		progress(5)
		taskID, err := s.Client.CreateAssetTask(ctx, payload)
		if err != nil {
			return nil, err
		}
		setCloud(taskID)
		deadline := time.Now().Add(time.Duration(budgetMinutes) * time.Minute)
		backoff := 5 * time.Second
		for {
			if time.Now().After(deadline) {
				return nil, apierr.Timeout("cloud generation exceeded polling budget").
					WithDetails(map[string]any{"cloud_task_id": taskID, "budget_minutes": budgetMinutes})
			}
			state, err := s.Client.GetAssetTask(ctx, taskID)
			if err != nil {
				return nil, err
			}
			progress(5 + state.Progress*90/100)
			switch state.Status {
			case "SUCCEEDED", "ARCHIVED":
				out, _ := json.Marshal(map[string]any{
					"cloud_task_id": taskID, "state": state.Status, "progress": state.Progress,
				})
				return out, nil
			case "FAILED", "CANCELLED":
				return nil, apierr.New(apierr.CodeUpstreamFailure, "cloud generation failed: "+state.Status).
					WithDetails(map[string]any{"cloud_task_id": taskID})
			}
			select {
			case <-ctx.Done():
				return nil, apierr.Timeout("polling cancelled")
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
		}
	})
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "start assets_generate job failed")
	}
	return map[string]any{"job_id": jobID}, nil
}

// toolPreview 试玩入口：默认 native 直接拉起本机可运行版本（构建产物由 arena.build
// 的本机目标产出，导出是长任务、走 job，不在这里同步构建）；mode=web 保留浏览器托管。
func (s *Server) toolPreview(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	switch mode := argString(args, "mode"); mode {
	case "", "native":
		return s.previewNative(root)
	case "web":
		return s.previewWeb(root, argInt(args, "port", 0))
	default:
		return nil, apierr.Invalid("preview mode 只支持 native|web").
			WithDetails(map[string]any{"mode": mode})
	}
}

func (s *Server) previewNative(root string) (any, error) {
	target := localbuild.HostTarget()
	artifact := filepath.Join(root, ".game-arena", "build", target, localbuild.OutputName(target))
	if _, err := os.Stat(artifact); err != nil {
		return nil, apierr.Unavailable("本地尚无本机可运行构建产物，先用 arena.build 构建本机目标").
			WithDetails(map[string]any{
				"target": target,
				"hint":   "arena.build targets=[\"" + target + "\"] 后再 arena.preview（无需打开 Godot 编辑器）",
			})
	}
	if target == "macos" {
		// macOS 产物为 zip（内含 .app），无法直接拉起：给出明确去向，不静默失败。
		return nil, apierr.Unavailable("macOS 构建产物为 zip，请解压后打开 .app 试玩").
			WithDetails(map[string]any{"path": artifact})
	}
	launch := s.LaunchPreview
	if launch == nil {
		launch = func(path string) (*exec.Cmd, error) {
			cmd := exec.Command(path)
			cmd.Dir = filepath.Dir(path)
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			return cmd, nil
		}
	}
	cmd, err := launch(artifact)
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "启动本机试玩程序失败")
	}
	sessionID := "prev-" + randomHex(8)
	s.mu.Lock()
	s.previews[sessionID] = &previewSession{cmd: cmd}
	s.mu.Unlock()
	return map[string]any{
		"session_id": sessionID,
		"pid":        cmd.Process.Pid,
		"path":       artifact,
		"target":     target,
	}, nil
}

func (s *Server) previewWeb(root string, port int) (any, error) {
	webDir := filepath.Join(root, ".game-arena", "build", "web")
	if _, err := os.Stat(filepath.Join(webDir, "index.html")); err != nil {
		return nil, apierr.Unavailable("本地尚无 Web 构建产物，先 arena.build web 目标").
			WithDetails(map[string]any{"hint": "arena.build targets=[\"web\"] 后再 preview"})
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, apierr.Wrap(err, apierr.CodeUnavailable, "listen preview port failed")
	}
	sessionID := "prev-" + randomHex(8)
	server := &http.Server{Handler: http.FileServer(http.Dir(webDir)), ReadHeaderTimeout: 10 * time.Second}
	s.mu.Lock()
	s.previews[sessionID] = &previewSession{server: server}
	s.mu.Unlock()
	go func() { _ = server.Serve(listener) }()
	actualPort := listener.Addr().(*net.TCPAddr).Port
	return map[string]any{
		"url":        fmt.Sprintf("http://127.0.0.1:%d/", actualPort),
		"session_id": sessionID,
	}, nil
}

func (s *Server) toolPreviewStop(args map[string]any) (any, error) {
	sessionID := argString(args, "session_id")
	s.mu.Lock()
	session, ok := s.previews[sessionID]
	if ok {
		delete(s.previews, sessionID)
	}
	s.mu.Unlock()
	if !ok {
		return nil, apierr.NotFound("preview session not found: " + sessionID)
	}
	session.stop()
	return map[string]any{"stopped": true, "session_id": sessionID}, nil
}

func (s *Server) toolAARFetch(args map[string]any) (any, error) {
	root := s.rootFrom(args)
	version := argString(args, "godot_version")
	result, err := s.AAR.Fetch(context.Background(), root, version)
	if err != nil {
		return nil, err
	}
	// 装配后按规格重生成设备配置（规格已同步时）。
	if env, err := s.syncFor(root).LoadSpec(); err == nil {
		writeConfigsFromSpec(root, env.Spec)
	}
	commitCheckpoint(root, "arena: aar assembled "+result.AARVersion)
	return result, nil
}

func randomHex(bytesLen int) string {
	buf := make([]byte, bytesLen)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
