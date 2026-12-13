// Package godotenv 探测本机 Godot 与导出模板就位情况（结构化环境报告）。
package godotenv

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Report 结构化环境探测结果，init/check 的 environment 字段与 unavailable 错误 details 共用。
type Report struct {
	Found      bool            `json:"found"`
	Path       string          `json:"path,omitempty"`
	Version    string          `json:"version,omitempty"`
	VersionRaw string          `json:"version_raw,omitempty"`
	Targets    map[string]bool `json:"targets"`
	Hint       string          `json:"hint,omitempty"`
}

// Discover 探测 Godot 二进制（ARENA_GODOT_BIN > PATH > 平台常见安装位置）并读版本。
func Discover() Report {
	path := findGodot()
	if path == "" {
		return Report{
			Found:   false,
			Targets: map[string]bool{},
			Hint:    installHint(),
		}
	}
	version := probeVersion(path)
	report := Report{
		Found:      true,
		Path:       path,
		VersionRaw: version,
		Targets:    map[string]bool{},
	}
	if v := parseVersion(version); v != "" {
		report.Version = v
		report.Targets = templateTargets(v)
	}
	return report
}

func findGodot() string {
	if env := strings.TrimSpace(os.Getenv("ARENA_GODOT_BIN")); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
		return env
	}
	for _, name := range []string{"godot", "godot.exe"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	home, _ := os.UserHomeDir()
	candidates := []string{}
	switch runtime.GOOS {
	case "windows":
		candidates = append(candidates,
			filepath.Join(home, "Downloads", "Godot_v4.5.1-stable_win64.exe"),
			`C:\Program Files\Godot\godot.exe`,
		)
	case "darwin":
		candidates = append(candidates, "/Applications/Godot.app/Contents/MacOS/Godot")
	case "linux":
		candidates = append(candidates,
			"/usr/local/bin/godot",
			filepath.Join(home, ".local", "bin", "godot"),
		)
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func probeVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ParseVersion 从 `godot --version` 输出（如 4.5.1.stable.official.…）取三段版本号。
func ParseVersion(raw string) string { return parseVersion(raw) }

func parseVersion(raw string) string {
	fields := strings.Fields(strings.TrimSpace(raw))
	if len(fields) == 0 {
		return ""
	}
	parts := strings.Split(fields[0], ".")
	if len(parts) < 3 {
		return ""
	}
	// Godot 输出形如 4.5.1.stable.*，只取前三段数字。
	for i := 0; i < 3; i++ {
		for _, r := range parts[i] {
			if r < '0' || r > '9' {
				return ""
			}
		}
	}
	return strings.Join(parts[:3], ".")
}

// templateTargets 判断各导出目标模板目录是否存在（按平台约定路径）。
func templateTargets(version string) map[string]bool {
	dir := exportTemplatesDir(version)
	out := map[string]bool{"web": false, "android": false, "arcade": false}
	if dir == "" {
		return out
	}
	if exists(filepath.Join(dir, "web_release")) || exists(filepath.Join(dir, "web_debug")) ||
		exists(filepath.Join(dir, "web_release.zip")) || exists(filepath.Join(dir, "web_debug.zip")) {
		out["web"] = true
	}
	if exists(filepath.Join(dir, "android_source.zip")) || exists(filepath.Join(dir, "android_debug.apk")) || exists(filepath.Join(dir, "android_release.apk")) {
		out["android"] = true
	}
	if exists(filepath.Join(dir, "linux_release.x86_64")) {
		out["arcade"] = true
	}
	return out
}

func exportTemplatesDir(version string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	rel := filepath.Join("export_templates", version+".stable")
	switch runtime.GOOS {
	case "windows":
		appData := os.Getenv("APPDATA")
		if appData == "" {
			return ""
		}
		return filepath.Join(appData, "Godot", rel)
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Godot", rel)
	default:
		return filepath.Join(home, ".local", "share", "godot", rel)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// InstallHintGodot 返回按平台的 Godot 安装指引（未探测到时附在 unavailable 错误里）。
func InstallHintGodot() string { return installHint() }

func installHint() string {
	switch runtime.GOOS {
	case "windows":
		return "安装 Godot 4.5.1.stable：从 https://godotengine.org/download/windows/ 下载 win64 版并加入 PATH，或设置 ARENA_GODOT_BIN 指向 godot.exe"
	case "darwin":
		return "安装 Godot 4.5.1.stable：从 https://godotengine.org/download/macos/ 下载并将 Godot.app 放到 /Applications，或设置 ARENA_GODOT_BIN"
	default:
		return "安装 Godot 4.5.1.stable：从 https://godotengine.org/download/linux/ 下载并放入 PATH（如 /usr/local/bin/godot），或设置 ARENA_GODOT_BIN"
	}
}

// GitInstallHint 返回按平台的 git 安装命令（init 缺 git 时用）。
func GitInstallHint() string {
	switch runtime.GOOS {
	case "windows":
		return "winget install Git.Git"
	case "darwin":
		return "brew install git"
	default:
		return "apt-get install -y git"
	}
}
