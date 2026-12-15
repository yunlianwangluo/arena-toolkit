// Package localcheck 是 execution-service acceptance 五项机器验收的本地移植
// （schema v1 §2.7），外加三项本地一致性检查。移植时去掉沙箱根约束（本地工程
// 路径由调用方显式给出），Godot 子进程超时口径保持 2 分钟。
// 规格/资源同步哈希不在本地门禁内：本地改动未 push 只表示云端参照过期，
// 不拦本地构建与运行；哈希仅在 push 时做乐观并发冲突检测。
package localcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/orientation"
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
		checkOrientationConsistency(projectDir),
		checkSerialSkeleton(projectDir),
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

// checkOrientationConsistency 校验屏幕方向硬参数的一致性：规格书 presentation.orientation
// 必须与 project.godot [display] 的视口宽高和 Android 方向锁一致。
// 规格未填方向时跳过（脚手架阶段规格允许为空，填规格后按规格校验）；工程缺少 [display] 时判负，
// 避免规格确认了横竖屏却没有落到真机显示上。
func checkOrientationConsistency(projectDir string) Check {
	specOrientation := ""
	if data, err := os.ReadFile(filepath.Join(projectDir, ".game-arena", "spec.json")); err == nil {
		var env struct {
			Spec map[string]any `json:"spec"`
		}
		if json.Unmarshal(data, &env) == nil && env.Spec != nil {
			normalized, err := orientation.ParseSpecOrientation(env.Spec)
			if err != nil {
				return Check{ID: "orientation_consistency", Passed: false, Detail: "规格书方向不合法：" + err.Error()}
			}
			specOrientation = normalized
		}
	}
	if specOrientation == "" {
		return Check{ID: "orientation_consistency", Passed: true, Detail: "规格未填方向，跳过屏幕方向一致性校验"}
	}
	project, err := os.ReadFile(filepath.Join(projectDir, "project.godot"))
	if err != nil {
		return Check{ID: "orientation_consistency", Passed: false, Detail: "无法读取 project.godot"}
	}
	width, height, handheld, found := parseDisplaySize(string(project))
	wantWidth, wantHeight, wantHandheld := orientation.Viewport(specOrientation)
	if !found {
		return Check{ID: "orientation_consistency", Passed: false, Detail: fmt.Sprintf("规格方向为 %s，但 project.godot 缺少 [display] 视口/方向配置，请重新 arena.init 并传入 orientation", specOrientation)}
	}
	if width != wantWidth || height != wantHeight || handheld != wantHandheld {
		return Check{ID: "orientation_consistency", Passed: false, Detail: fmt.Sprintf("规格方向为 %s（%dx%d/orientation=%d），与工程显示不一致（%dx%d/orientation=%d），请按确认方向重新 arena.init 或修正 project.godot [display]", specOrientation, wantWidth, wantHeight, wantHandheld, width, height, handheld)}
	}
	return Check{ID: "orientation_consistency", Passed: true, Detail: fmt.Sprintf("屏幕方向一致：%s（%dx%d）", specOrientation, width, height)}
}

// parseDisplaySize 解析 project.godot [display] 的视口宽高与方向锁。
func parseDisplaySize(content string) (width, height, handheld int, found bool) {
	keys := map[string]int{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "window/size/viewport_width=") ||
			strings.HasPrefix(line, "window/size/viewport_height=") ||
			strings.HasPrefix(line, "window/handheld/orientation=") {
			key, value, _ := strings.Cut(line, "=")
			if n, err := strconv.Atoi(strings.TrimSpace(strings.Trim(value, "\""))); err == nil {
				keys[strings.TrimSpace(key)] = n
			}
		}
	}
	width, okW := keys["window/size/viewport_width"]
	height, okH := keys["window/size/viewport_height"]
	handheld, okO := keys["window/handheld/orientation"]
	if !okW || !okH || !okO {
		return 0, 0, 0, false
	}
	return width, height, handheld, true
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
		return Check{ID: "serial_init", Passed: false, Detail: "串口骨架缺少开发期虚拟下位机联调通道"}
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
	return Check{ID: "serial_init", Passed: true, Detail: "串口骨架已注册（机台串口必备，虚拟下位机仅开发期联调用）"}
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
	// gdap 与 AAR 本体缺一不可：只有 gdap 而 AAR 缺失/被删时插件无法注册。
	if _, err := os.Stat(filepath.Join(projectDir, "addons", "game_arena_bridge", "game_arena_bridge-release.aar")); err != nil {
		return Check{ID: "aar_assembly", Passed: false, Detail: "桥接 AAR 本体缺失（addons/game_arena_bridge/game_arena_bridge-release.aar），重新执行 arena.aar_fetch 装配"}
	}
	// Godot 4.5 的 v1 插件只从 android/plugins/ 扫描；缺这一步 APK 里插件不会注册，真机串口不通。
	if _, err := os.Stat(filepath.Join(projectDir, "android", "plugins", "game_arena_bridge.gdap")); err != nil {
		return Check{ID: "aar_assembly", Passed: false, Detail: "桥接插件未复制到 android/plugins/（重新执行 arena.aar_fetch 装配）"}
	}
	// Godot 4.5 按 gdap 的 binary 字段在 android/plugins/ 加载 AAR 本体：两处 AAR 必须同时存在且一致，
	// 否则 APK 会继续打包旧 AAR（缺最新桥接方法）。
	addonAAR := filepath.Join(projectDir, "addons", "game_arena_bridge", "game_arena_bridge-release.aar")
	pluginAAR := filepath.Join(projectDir, "android", "plugins", "game_arena_bridge-release.aar")
	if _, err := os.Stat(pluginAAR); err != nil {
		return Check{ID: "aar_assembly", Passed: false, Detail: "桥接 AAR 未复制到 android/plugins/（重新执行 arena.aar_fetch 装配）"}
	}
	addonHash, err := canonical.HashFile(addonAAR)
	if err != nil {
		return Check{ID: "aar_assembly", Passed: false, Detail: "读取桥接 AAR 失败（重新执行 arena.aar_fetch 装配）"}
	}
	pluginHash, err := canonical.HashFile(pluginAAR)
	if err != nil || pluginHash != addonHash {
		return Check{ID: "aar_assembly", Passed: false, Detail: "android/plugins 下的桥接 AAR 与 addons 不一致（重新执行 arena.aar_fetch 装配）"}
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
