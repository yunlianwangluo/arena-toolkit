// Package scaffold 生成本地 Godot 工程脚手架（schema v1 §2.2 的本地半边）。
// 平台受管文件写后登记进 .game-arena/platform-manifest.json，arena update
// 只覆盖清单内文件，用户自写代码永不覆盖。
package scaffold

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/godotenv"
	"github.com/gamearena/arena-toolkit/internal/orientation"
	"github.com/gamearena/arena-toolkit/internal/touchscreen"
	"github.com/gamearena/arena-toolkit/templates"
)

// Options 脚手架选项。
type Options struct {
	Root           string
	ProjectName    string
	LocalSerial    bool
	CloudTunnel    bool
	Orientation    string         // 屏幕方向硬参数：landscape/portrait（见 orientation 归一化）；空按横屏兜底
	ProductType    string         // 产品线硬参数：android_mcu/pure_mcu（见 touchscreen 归一化）；空按 android_mcu 兜底
	Touchscreen    string         // 触屏硬参数：touch/non_touch（见 touchscreen 归一化）；空按非触屏兜底
	BackendEntry   string         // 后台入口硬参数：5click/long_press_pin/physical_combo/mcu_button/menu_combo；空表示未指定
	Serial         map[string]any // 串口五项（缺省协议默认）
	CloudTunnelCfg map[string]any
}

// Result 初始化结果。
type Result struct {
	Root           string          `json:"project_root"`
	Files          []string        `json:"files"`
	GitInitialized bool            `json:"git_initialized"`
	Orientation    string          `json:"orientation"`
	ProductType    string          `json:"product_type"`
	Touchscreen    string          `json:"touchscreen"`
	BackendEntry   string          `json:"backend_entry"`
	SerialPort     string          `json:"serial_port"`
	SerialBaudRate int             `json:"serial_baud_rate"`
	Environment    godotenv.Report `json:"environment"`
	Warnings       []string        `json:"warnings,omitempty"`
}

type manifestFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type platformManifest struct {
	SchemaVersion int            `json:"schema_version"`
	Files         []manifestFile `json:"files"`
}

// Write 写脚手架并初始化 git。git 缺失时在写任何文件前返回 unavailable。
func Write(opts Options) (Result, error) {
	if _, err := orientation.Normalize(opts.Orientation); err != nil {
		return Result{}, apierr.Invalid(err.Error())
	}
	productType, err := touchscreen.NormalizeProductType(opts.ProductType)
	if err != nil {
		return Result{}, apierr.Invalid(err.Error())
	}
	if productType == touchscreen.ProductPureMCU {
		return Result{}, apierr.Invalid("纯 MCU 产品线（B线）不走 arena.init：本工具只脚手化 Android+MCU（A线）Godot 工程；请按 SKILL 附录 A 先定 MCU 型号/开发环境、显示与驱动类型、IO 映射表，定稿后再开发固件")
	}
	touchNormalized, err := touchscreen.NormalizeTouch(opts.Touchscreen)
	if err != nil {
		return Result{}, apierr.Invalid(err.Error())
	}
	backendNormalized, err := touchscreen.NormalizeBackendEntry(opts.BackendEntry)
	if err != nil {
		return Result{}, apierr.Invalid(err.Error())
	}
	if err := touchscreen.ValidateCombo(touchNormalized, backendNormalized); err != nil {
		return Result{}, apierr.Invalid(err.Error())
	}
	if _, err := exec.LookPath("git"); err != nil {
		return Result{}, apierr.Unavailable("未找到 git，无法初始化本地工程版本管理").
			WithDetails(map[string]any{"hint": godotenv.GitInstallHint()})
	}
	root := opts.Root
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "create project dir failed")
	}

	var managed []string
	write := func(rel string, data []byte, perm os.FileMode) error {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(full, data, perm); err != nil {
			return err
		}
		managed = append(managed, rel)
		return nil
	}
	writeTemplate := func(name, rel string) error {
		data, err := templates.FS.ReadFile(name)
		if err != nil {
			return err
		}
		return write(rel, data, 0o644)
	}

	if err := write("project.godot", []byte(projectGodot(opts)), 0o644); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write project.godot failed")
	}
	if err := write("scenes/main.tscn", []byte(mainScene), 0o644); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write scenes/main.tscn failed")
	}
	for _, pairs := range [][2]string{
		{"AGENTS.md", "AGENTS.md"},
		{"SKILL.md", "SKILL.md"},
		{"export_presets.cfg", "export_presets.cfg"},
	} {
		if err := writeTemplate(pairs[0], pairs[1]); err != nil {
			return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write template "+pairs[1]+" failed")
		}
	}
	// 过场视频播放骨架：VideoStreamPlayer 封装，供过场/片头/转场直接调用。
	if err := writeTemplate("cutscene_player.gd", "scripts/cutscene/cutscene_player.gd"); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write cutscene_player.gd failed")
	}
	if opts.LocalSerial {
		for _, pairs := range [][2]string{
			{"serial_bridge.gd", "scripts/serial_bridge.gd"},
			{"virtual_mcu.gd", "scripts/virtual_mcu.gd"},
		} {
			if err := writeTemplate(pairs[0], pairs[1]); err != nil {
				return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write template "+pairs[1]+" failed")
			}
		}
	}
	if opts.CloudTunnel {
		if err := writeTemplate("cloud_tunnel.gd", "scripts/cloud_tunnel.gd"); err != nil {
			return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write cloud_tunnel.gd failed")
		}
	}
	tunnelCfg := opts.CloudTunnelCfg
	if opts.CloudTunnel && tunnelCfg == nil {
		tunnelCfg = map[string]any{}
	}
	if err := WriteSerialConfigs(root, opts.Serial, tunnelCfg); err != nil {
		return Result{}, err
	}
	if opts.LocalSerial {
		managed = append(managed, "scripts/serial_config.json")
	}
	if opts.CloudTunnel {
		managed = append(managed, "scripts/cloud_tunnel_config.json")
	}
	if err := write(".gitignore", []byte(gitignore), 0o644); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write .gitignore failed")
	}
	for _, dir := range []string{"assets", "scenes", "scripts", ".game-arena"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "create dir failed")
		}
	}
	emptySpec := []byte("{\n  \"spec_version\": 0,\n  \"hash\": \"\",\n  \"spec\": {}\n}\n")
	if err := write(".game-arena/spec.json", emptySpec, 0o644); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write spec placeholder failed")
	}
	emptyRes := []byte("{\n  \"spec_version\": 0,\n  \"hash\": \"\",\n  \"items\": []\n}\n")
	if err := write(".game-arena/resources.json", emptyRes, 0o644); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write resources placeholder failed")
	}

	// 占位信封不算平台受管文件（用户编辑后同步状态接管），从清单剔除。
	managed = filterOut(managed, ".game-arena/spec.json", ".game-arena/resources.json")
	if err := RegisterManaged(root, managed); err != nil {
		return Result{}, apierr.New(apierr.CodeUnavailable, "write platform manifest failed: "+err.Error())
	}
	managed = append(managed, ".game-arena/platform-manifest.json")
	sort.Strings(managed)

	gitInit, err := initGit(root)
	if err != nil {
		return Result{}, err
	}

	report := godotenv.Discover()
	resolvedOrientation, _ := orientation.Normalize(opts.Orientation)
	if resolvedOrientation == "" {
		resolvedOrientation = orientation.Landscape
	}
	resolvedProductType := productType
	if resolvedProductType == "" {
		resolvedProductType = touchscreen.ProductAndroidMCU
	}
	resolvedTouch := touchNormalized
	if resolvedTouch == "" {
		resolvedTouch = touchscreen.NonTouch
	}
	// 串口硬参数回显：从最终落盘配置读回端口/波特率（显式 Serial 覆盖默认，含 arena.init 传入的确认值）。
	serialPort, serialBaud := "ttyS0", 115200
	if opts.Serial != nil {
		if v, ok := opts.Serial["port"].(string); ok && strings.TrimSpace(v) != "" {
			serialPort = v
		}
		if n, ok := opts.Serial["baud_rate"]; ok {
			switch x := n.(type) {
			case int:
				if x != 0 {
					serialBaud = x
				}
			case float64:
				if int(x) != 0 {
					serialBaud = int(x)
				}
			case int64:
				if int(x) != 0 {
					serialBaud = int(x)
				}
			}
		}
	}
	result := Result{Root: root, Files: managed, GitInitialized: gitInit, Orientation: resolvedOrientation, ProductType: resolvedProductType, Touchscreen: resolvedTouch, BackendEntry: backendNormalized, SerialPort: serialPort, SerialBaudRate: serialBaud, Environment: report}
	if !report.Found {
		result.Warnings = append(result.Warnings, "未探测到 Godot："+report.Hint)
	}
	return result, nil
}

// WriteSerialConfigs 按当前规格重生成两份设备配置（不采用已存在跳过语义）。
func WriteSerialConfigs(root string, serial, tunnel map[string]any) error {
	serialCfg := map[string]any{
		"port":      "ttyS0",
		"baud_rate": 115200,
		"data_bits": 8,
		"stop_bits": 1,
		"parity":    "none",
	}
	for key, value := range serial {
		serialCfg[key] = value
	}
	if err := writeJSONFile(filepath.Join(root, "scripts", "serial_config.json"), serialCfg); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "write serial_config.json failed")
	}
	if tunnel != nil {
		tunnelCfg := map[string]any{
			"host": "", "port": 0, "chip_id": "", "firmware_version": "", "device_type": 0,
		}
		for key, value := range tunnel {
			tunnelCfg[key] = value
		}
		if err := writeJSONFile(filepath.Join(root, "scripts", "cloud_tunnel_config.json"), tunnelCfg); err != nil {
			return apierr.Wrap(err, apierr.CodeUnavailable, "write cloud_tunnel_config.json failed")
		}
	}
	return nil
}

func writeJSONFile(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o640)
}

// RegisterManaged 把已写入文件登记/更新进 platform-manifest.json（按路径去重）。
func RegisterManaged(root string, relPaths []string) error {
	manifest := platformManifest{SchemaVersion: 1}
	byPath := map[string]string{}
	if data, err := os.ReadFile(filepath.Join(root, ".game-arena", "platform-manifest.json")); err == nil {
		var existing platformManifest
		if json.Unmarshal(data, &existing) == nil {
			for _, f := range existing.Files {
				byPath[f.Path] = f.SHA256
			}
		}
	}
	for _, rel := range relPaths {
		full := filepath.Join(root, filepath.FromSlash(rel))
		hash, err := canonical.HashFile(full)
		if err != nil {
			return fmt.Errorf("hash managed file %s: %w", rel, err)
		}
		byPath[rel] = hash
	}
	for path, hash := range byPath {
		manifest.Files = append(manifest.Files, manifestFile{Path: path, SHA256: hash})
	}
	sort.Slice(manifest.Files, func(i, j int) bool { return manifest.Files[i].Path < manifest.Files[j].Path })
	return writeJSONFile(filepath.Join(root, ".game-arena", "platform-manifest.json"), manifest)
}

func filterOut(paths []string, drop ...string) []string {
	skip := map[string]bool{}
	for _, d := range drop {
		skip[d] = true
	}
	out := paths[:0]
	for _, p := range paths {
		if !skip[p] {
			out = append(out, p)
		}
	}
	return out
}

func initGit(root string) (bool, error) {
	initialized := false
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		if err := runGit(root, "init", "-q"); err != nil {
			return false, apierr.Wrap(err, apierr.CodeUnavailable, "git init failed")
		}
		initialized = true
	}
	// 未配置身份时写入仅本仓库生效的默认身份，用户无需学习 git。
	if out, _ := exec.Command("git", "-C", root, "config", "user.email").Output(); strings.TrimSpace(string(out)) == "" {
		_ = runGit(root, "config", "user.email", "arena@localhost")
	}
	if out, _ := exec.Command("git", "-C", root, "config", "user.name").Output(); strings.TrimSpace(string(out)) == "" {
		_ = runGit(root, "config", "user.name", "arena-toolkit")
	}
	_ = runGit(root, "add", "-A")
	status, _ := exec.Command("git", "-C", root, "status", "--porcelain").Output()
	if strings.TrimSpace(string(status)) != "" {
		if err := runGit(root, "commit", "-q", "-m", "arena: init scaffold"); err != nil && !initialized {
			return initialized, nil
		} else if err != nil {
			return initialized, apierr.Wrap(err, apierr.CodeUnavailable, "git initial commit failed")
		}
	}
	return initialized, nil
}

func runGit(root string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
	}
	return nil
}

func projectGodot(opts Options) string {
	var b strings.Builder
	b.WriteString("; Engine configuration file.\n; It's best edited using the editor UI and not directly,\n; since the parameters that go here are not all obvious.\n;\n; Format:\n;   [section] ; section goes between footprint and subsections\n;   param=value ; assign values to parameters\n\nconfig_version=5\n\n[application]\n\n")
	name := opts.ProjectName
	if name == "" {
		name = "GameArenaProject"
	}
	b.WriteString(fmt.Sprintf("config/name=\"%s\"\n", name))
	b.WriteString("run/main_scene=\"res://scenes/main.tscn\"\nconfig/features=PackedStringArray(\"4.5\", \"GL Compatibility\")\n")
	o, _ := orientation.Normalize(opts.Orientation)
	w, h, handheld := orientation.Viewport(o)
	b.WriteString(fmt.Sprintf("\n[display]\n\nwindow/size/viewport_width=%d\nwindow/size/viewport_height=%d\nwindow/stretch/mode=\"canvas_items\"\nwindow/stretch/aspect=\"keep\"\n; 屏幕方向硬参数：与规格书 presentation.orientation 一致，由 arena.init 落盘；\n; Android 清单里的 screenOrientation 由该设置生成，缺省是 landscape（0=横屏/1=竖屏）。\nwindow/handheld/orientation=%d\n", w, h, handheld))
	if touch, _ := touchscreen.NormalizeTouch(opts.Touchscreen); touch != "" || opts.BackendEntry != "" {
		backend, _ := touchscreen.NormalizeBackendEntry(opts.BackendEntry)
		b.WriteString(fmt.Sprintf("; 触屏/后台入口硬参数：touchscreen=%s backend_entry=%s（与规格书 hardware.touchscreen/backend_entry 一致；触屏禁止 5click）\n", touch, backend))
	}
	if opts.LocalSerial || opts.CloudTunnel {
		b.WriteString("\n[autoload]\n\n")
	}
	if opts.LocalSerial {
		b.WriteString("GameArenaSerial=\"*res://scripts/serial_bridge.gd\"\n")
	}
	if opts.CloudTunnel {
		b.WriteString("GameArenaCloudTunnel=\"*res://scripts/cloud_tunnel.gd\"\n")
	}
	b.WriteString("\n[rendering]\n\nrenderer/rendering_method=\"gl_compatibility\"\nrenderer/rendering_method.mobile=\"gl_compatibility\"\n; Android 导出校验要求 ETC2/ASTC 纹理导入开启，缺失时 Godot 静默判负\ntextures/vram_compression/import_etc2_astc=true\n")
	return b.String()
}

const mainScene = "[gd_scene load_steps=1 format=3 uid=\"uid://arena_main_scene\"]\n\n[node name=\"Main\" type=\"Node2D\"]\n"

const gitignore = "# Godot 缓存与导入产物\n.godot/\n.import/\n\n# 构建与导出产物\nexports/\n.game-arena/build/\n.game-arena/jobs/\n\n# 本地过程文件（留本地，不进版本库）\n.game-arena/ui-mockups/\n.game-arena/3d-src/\n.game-arena/screenshots/\n.game-arena/tmp/\n\n# 临时、备份与日志文件\n*.log\n*.tmp\n*.bak-*\n"
