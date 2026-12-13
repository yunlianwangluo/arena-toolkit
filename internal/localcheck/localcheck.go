// Package localcheck 是 execution-service acceptance 五项机器验收的本地移植
// （schema v1 §2.7），外加四项本地一致性检查。移植时去掉沙箱根约束（本地工程
// 路径由调用方显式给出），Godot 子进程超时口径保持 2 分钟。
package localcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/canonical"
)

// Check 单项验收结果（字段与服务端 acceptance 五项同名同口径）。
type Check struct {
	ID     string `json:"id"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// Runner 本地验收执行器。
type Runner struct {
	GodotBin string
	Timeout  time.Duration
	// RunHeadless 可注入以便测试；为 nil 时走真实 Godot 子进程。
	RunHeadless func(ctx context.Context, bin, projectDir string) (string, error)
}

// New 构造验收执行器；超时缺省 2 分钟。
func New(godotBin string) *Runner {
	return &Runner{GodotBin: godotBin, Timeout: 2 * time.Minute}
}

func (r *Runner) timeout() time.Duration {
	if r.Timeout <= 0 {
		return 2 * time.Minute
	}
	return r.Timeout
}

// Run 依次执行全部验收项，返回全部结果（不短路，Agent 一次看到所有缺口）。
func (r *Runner) Run(ctx context.Context, projectDir string) []Check {
	return []Check{
		checkProjectGodot(projectDir),
		checkMainScene(projectDir),
		checkProjectLayout(projectDir),
		r.checkScriptsParse(ctx, projectDir),
		checkExportPreset(projectDir),
		checkSerialSkeleton(projectDir),
		checkSyncHashes(projectDir),
		checkManifestFiles(projectDir),
		checkAARAssembly(projectDir),
	}
}

func checkProjectGodot(projectDir string) Check {
	if _, err := os.Stat(filepath.Join(projectDir, "project.godot")); err != nil {
		return Check{ID: "project_godot", Passed: false, Detail: "缺少 project.godot"}
	}
	return Check{ID: "project_godot", Passed: true, Detail: "project.godot 存在"}
}

func checkMainScene(projectDir string) Check {
	data, err := os.ReadFile(filepath.Join(projectDir, "project.godot"))
	if err != nil {
		return Check{ID: "main_scene", Passed: false, Detail: "无法读取 project.godot"}
	}
	scene := mainScenePath(string(data))
	if scene == "" {
		return Check{ID: "main_scene", Passed: false, Detail: "未配置 run/main_scene"}
	}
	if _, err := os.Stat(filepath.Join(projectDir, filepath.FromSlash(scene))); err != nil {
		return Check{ID: "main_scene", Passed: false, Detail: "主场景文件不存在：" + scene}
	}
	return Check{ID: "main_scene", Passed: true, Detail: "主场景可加载：" + scene}
}

func mainScenePath(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "run/main_scene=") {
			continue
		}
		value := strings.TrimPrefix(line, "run/main_scene=")
		value = strings.Trim(value, "\"")
		return strings.TrimPrefix(value, "res://")
	}
	return ""
}

// layoutRootFiles 允许直接放在 scripts/、scenes/、assets/ 根下的平台受管文件；
// 其余用户文件必须进按职责/角色命名的子目录（AGENTS.md §2）。
var layoutRootFiles = []struct {
	Dir   string
	Allow map[string]bool
}{
	{"scripts", map[string]bool{
		"serial_bridge.gd": true, "virtual_mcu.gd": true, "cloud_tunnel.gd": true,
		"serial_config.json": true, "cloud_tunnel_config.json": true,
	}},
	{"scenes", map[string]bool{"main.tscn": true}},
	{"assets", map[string]bool{"manifest.json": true}},
}

// checkProjectLayout 强制工程目录结构（AGENTS.md §2）：脚本进 scripts/、场景进 scenes/、
// 素材进 assets/，且三个目录内部按职责/角色分子目录；根目录只允许平台受管文件与入口场景。
func checkProjectLayout(projectDir string) Check {
	entries, err := os.ReadDir(projectDir)
	if err != nil {
		return Check{ID: "project_layout", Passed: false, Detail: "无法读取工程根目录"}
	}
	entryScene := ""
	if data, err := os.ReadFile(filepath.Join(projectDir, "project.godot")); err == nil {
		entryScene = filepath.Base(mainScenePath(string(data)))
	}
	var violations []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		switch strings.ToLower(filepath.Ext(name)) {
		case ".gd":
			violations = append(violations, name+" 应放 scripts/")
		case ".tscn":
			if name != entryScene {
				violations = append(violations, name+" 应放 scenes/")
			}
		case ".png", ".jpg", ".jpeg", ".webp", ".svg", ".ogg", ".wav", ".mp3", ".mp4", ".glb", ".gltf":
			violations = append(violations, name+" 应放 assets/")
		}
	}
	for _, dir := range []string{"scripts", "scenes", "assets"} {
		if info, err := os.Stat(filepath.Join(projectDir, dir)); err != nil || !info.IsDir() {
			violations = append(violations, "缺少目录 "+dir+"/")
		}
	}
	for _, rule := range layoutRootFiles {
		children, err := os.ReadDir(filepath.Join(projectDir, rule.Dir))
		if err != nil {
			continue // 目录缺失已在上方记违规
		}
		for _, child := range children {
			name := child.Name()
			// 隐藏文件（.gitkeep 等）与 Godot 生成的 .uid/.import 边车不参与子目录判定。
			if child.IsDir() || rule.Allow[name] || strings.HasPrefix(name, ".") {
				continue
			}
			ext := strings.ToLower(filepath.Ext(name))
			if ext == ".uid" || ext == ".import" {
				continue
			}
			violations = append(violations, rule.Dir+"/"+name+" 应放 "+rule.Dir+"/<子目录>/")
		}
	}
	if len(violations) > 0 {
		return Check{ID: "project_layout", Passed: false, Detail: "工程结构不合规：" + strings.Join(violations, "；")}
	}
	return Check{ID: "project_layout", Passed: true, Detail: "目录结构合规：scripts/ scenes/ assets/ 均按子目录管理"}
}

func (r *Runner) checkScriptsParse(ctx context.Context, projectDir string) Check {
	if r.GodotBin == "" {
		return Check{ID: "scripts_parse", Passed: false, Detail: "未找到 Godot 可执行文件（设置 ARENA_GODOT_BIN 或安装到 PATH）"}
	}
	runCtx, cancel := context.WithTimeout(ctx, r.timeout())
	defer cancel()
	run := r.RunHeadless
	if run == nil {
		run = func(ctx context.Context, bin, dir string) (string, error) {
			cmd := exec.CommandContext(ctx, bin, "--headless", "--path", dir, "--quit")
			out, err := cmd.CombinedOutput()
			return string(out), err
		}
	}
	text, err := run(runCtx, r.GodotBin, projectDir)
	if strings.Contains(text, "SCRIPT ERROR") || strings.Contains(text, "Parse Error") {
		detail := errorExcerpt(text)
		if detail == "" {
			detail = "（Godot 未输出具体位置）"
		}
		return Check{ID: "scripts_parse", Passed: false, Detail: "脚本存在解析错误：" + detail}
	}
	if err != nil {
		detail := strings.TrimSpace(err.Error())
		if excerpt := errorExcerpt(text); excerpt != "" {
			detail += "：" + excerpt
		}
		return Check{ID: "scripts_parse", Passed: false, Detail: "Godot 导入失败：" + detail}
	}
	return Check{ID: "scripts_parse", Passed: true, Detail: "脚本无解析错误"}
}

func errorExcerpt(text string) string {
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, 8)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "SCRIPT ERROR") || strings.Contains(trimmed, "Parse Error") ||
			strings.Contains(trimmed, ".gd:") || strings.HasPrefix(trimmed, "at: ") {
			kept = append(kept, trimmed)
			if len(kept) >= 8 {
				break
			}
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return strings.Join(kept, " | ")
}

func checkExportPreset(projectDir string) Check {
	data, err := os.ReadFile(filepath.Join(projectDir, "export_presets.cfg"))
	if err != nil {
		return Check{ID: "export_ok", Passed: false, Detail: "缺少 export_presets.cfg"}
	}
	if !strings.Contains(string(data), `platform="Android"`) {
		return Check{ID: "export_ok", Passed: false, Detail: "导出预设缺少 Android 平台"}
	}
	return Check{ID: "export_ok", Passed: true, Detail: "导出预设可用"}
}

// checkSerialSkeleton 与服务端同口径：未启用串口模块时直接通过。
func checkSerialSkeleton(projectDir string) Check {
	data, err := os.ReadFile(filepath.Join(projectDir, "scripts", "serial_bridge.gd"))
	if err != nil {
		return Check{ID: "serial_init", Passed: true, Detail: "未启用本地串口模块"}
	}
	content := string(data)
	if !strings.Contains(content, "GameArenaBridge") {
		return Check{ID: "serial_init", Passed: false, Detail: "串口骨架未走平台桥接"}
	}
	if !strings.Contains(content, "virtual_mcu") {
		return Check{ID: "serial_init", Passed: false, Detail: "串口骨架缺少虚拟下位机降级"}
	}
	if _, err := os.Stat(filepath.Join(projectDir, "scripts", "virtual_mcu.gd")); err != nil {
		return Check{ID: "serial_init", Passed: false, Detail: "缺少虚拟下位机桩 virtual_mcu.gd"}
	}
	project, err := os.ReadFile(filepath.Join(projectDir, "project.godot"))
	if err != nil {
		return Check{ID: "serial_init", Passed: false, Detail: "无法读取 project.godot"}
	}
	if !strings.Contains(string(project), "res://scripts/serial_bridge.gd") {
		return Check{ID: "serial_init", Passed: false, Detail: "串口骨架未注册为 autoload"}
	}
	return Check{ID: "serial_init", Passed: true, Detail: "串口骨架已注册并带虚拟下位机降级"}
}

// checkSyncHashes 校验 .game-arena/spec.json 与 resources.json 信封哈希与内容一致。
func checkSyncHashes(projectDir string) Check {
	type envelope struct {
		Hash string          `json:"hash"`
		Spec json.RawMessage `json:"spec"`
	}
	specData, err := os.ReadFile(filepath.Join(projectDir, ".game-arena", "spec.json"))
	if err != nil {
		return Check{ID: "sync_hashes", Passed: false, Detail: "缺少 .game-arena/spec.json（先 arena init 或 spec 同步）"}
	}
	var env envelope
	if err := json.Unmarshal(specData, &env); err != nil {
		return Check{ID: "sync_hashes", Passed: false, Detail: "spec.json 损坏：" + err.Error()}
	}
	if env.Hash != "" && len(env.Spec) > 0 {
		hash, err := canonical.HashJSON(env.Spec)
		if err != nil || hash != env.Hash {
			return Check{ID: "sync_hashes", Passed: false, Detail: "spec.json 内容哈希与信封不一致"}
		}
	}
	type resEnvelope struct {
		Hash  string          `json:"hash"`
		Items json.RawMessage `json:"items"`
	}
	resData, err := os.ReadFile(filepath.Join(projectDir, ".game-arena", "resources.json"))
	if err != nil {
		return Check{ID: "sync_hashes", Passed: false, Detail: "缺少 .game-arena/resources.json"}
	}
	var resEnv resEnvelope
	if err := json.Unmarshal(resData, &resEnv); err != nil {
		return Check{ID: "sync_hashes", Passed: false, Detail: "resources.json 损坏：" + err.Error()}
	}
	if resEnv.Hash != "" && len(resEnv.Items) > 0 {
		hash, err := canonical.HashJSON(resEnv.Items)
		if err != nil || hash != resEnv.Hash {
			return Check{ID: "sync_hashes", Passed: false, Detail: "resources.json 内容哈希与信封不一致"}
		}
	}
	return Check{ID: "sync_hashes", Passed: true, Detail: "spec/resources 本地哈希一致"}
}

// checkManifestFiles 校验 assets/manifest.json 登记的每个文件存在且哈希一致。
func checkManifestFiles(projectDir string) Check {
	data, err := os.ReadFile(filepath.Join(projectDir, "assets", "manifest.json"))
	if err != nil {
		return Check{ID: "manifest_files", Passed: true, Detail: "无 assets/manifest.json（尚未 pull 素材时跳过）"}
	}
	var manifest struct {
		Items []struct {
			Role   string `json:"role"`
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return Check{ID: "manifest_files", Passed: false, Detail: "manifest.json 损坏：" + err.Error()}
	}
	for _, item := range manifest.Items {
		full := filepath.Join(projectDir, filepath.FromSlash(item.Path))
		hash, err := canonical.HashFile(full)
		if err != nil {
			return Check{ID: "manifest_files", Passed: false, Detail: fmt.Sprintf("素材缺失 %s（%s）", item.Role, item.Path)}
		}
		if item.SHA256 != "" && hash != item.SHA256 {
			return Check{ID: "manifest_files", Passed: false, Detail: fmt.Sprintf("素材哈希不符 %s（%s）", item.Role, item.Path)}
		}
	}
	return Check{ID: "manifest_files", Passed: true, Detail: fmt.Sprintf("manifest 登记 %d 项且文件哈希一致", len(manifest.Items))}
}

// checkAARAssembly 硬件模块启用时要求桥接插件装配到位（.gdap 存在）。
func checkAARAssembly(projectDir string) Check {
	enabled := false
	if data, err := os.ReadFile(filepath.Join(projectDir, ".game-arena", "spec.json")); err == nil {
		var env struct {
			Spec struct {
				Modules map[string]bool `json:"modules"`
			} `json:"spec"`
		}
		if json.Unmarshal(data, &env) == nil {
			enabled = env.Spec.Modules["local_serial"] || env.Spec.Modules["cloud_tunnel"]
		}
	}
	if !enabled {
		// 无规格或模块未开时以骨架文件存在性兜底判断。
		if _, err := os.Stat(filepath.Join(projectDir, "scripts", "serial_bridge.gd")); err != nil {
			if _, err := os.Stat(filepath.Join(projectDir, "scripts", "cloud_tunnel.gd")); err != nil {
				return Check{ID: "aar_assembly", Passed: true, Detail: "未启用硬件模块"}
			}
		}
		enabled = true
	}
	gdap := filepath.Join(projectDir, "addons", "game_arena_bridge", "game_arena_bridge.gdap")
	if _, err := os.Stat(gdap); err != nil {
		return Check{ID: "aar_assembly", Passed: false, Detail: "硬件模块已启用但桥接 AAR 未装配（先 arena.aar_fetch）"}
	}
	return Check{ID: "aar_assembly", Passed: true, Detail: "桥接插件已装配"}
}

// AllPassed 汇总全部通过。
func AllPassed(checks []Check) bool {
	for _, c := range checks {
		if !c.Passed {
			return false
		}
	}
	return true
}
