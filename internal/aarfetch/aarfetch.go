// Package aarfetch 实现 AAR 受控拉取与本地装配（gap-analysis §3.5）：
// 按本地 Godot 版本查已验证矩阵 → 签名 URL 下载 → SHA256 校验 →
// 只写入 fat AAR 与生成的 .gdap（不拷贝 Java shim 源码）→ 在导出预设中
// 启用 Gradle 构建与桥接插件。装配文件登记进 platform-manifest 受管清单。
package aarfetch

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/client"
	"github.com/gamearena/arena-toolkit/internal/godotenv"
	"github.com/gamearena/arena-toolkit/internal/scaffold"
	"github.com/gamearena/arena-toolkit/templates"
)

// Result 拉取装配结果。
type Result struct {
	GodotVersion string `json:"godot_version"`
	AARVersion   string `json:"aar_version"`
	SHA256       string `json:"sha256"`
	CachePath    string `json:"cache_path"`
	Assembled    bool   `json:"assembled"`
}

// Service AAR 拉取服务。
type Service struct {
	Client   *client.Client
	CacheDir string // 缺省 ~/.game-arena/aar
}

func (s *Service) cacheDir() string {
	if s.CacheDir != "" {
		return s.CacheDir
	}
	if env := os.Getenv("ARENA_AAR_CACHE_DIR"); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".game-arena", "aar")
}

// Fetch 按 Godot 版本拉取并校验 AAR 到本地缓存，再装配进工程。
func (s *Service) Fetch(ctx context.Context, projectRoot, godotVersion string) (Result, error) {
	if godotVersion == "" {
		report := godotenv.Discover()
		godotVersion = report.Version
		if godotVersion == "" {
			return Result{}, apierr.Unavailable("无法探测本机 Godot 版本").
				WithDetails(map[string]any{"hint": godotenv.InstallHintGodot()})
		}
	}
	// godotVersion 会进入缓存目录路径，先拒绝路径分隔与 ..，避免写出缓存根目录。
	if strings.ContainsAny(godotVersion, "/\\") || strings.Contains(godotVersion, "..") {
		return Result{}, apierr.Invalid("Godot 版本不合法: " + godotVersion)
	}
	entries, err := s.Client.ListAAR(ctx, godotVersion)
	if err != nil {
		return Result{}, err
	}
	if len(entries) == 0 {
		return Result{}, apierr.New(apierr.CodeUnsupportedVersion,
			"Godot 版本未命中 AAR 已验证矩阵: "+godotVersion).
			WithDetails(map[string]any{"godot_version": godotVersion})
	}
	entry := entries[0]
	if entry.DownloadURL == "" {
		return Result{}, apierr.New(apierr.CodeUnsupportedVersion, "索引条目缺少下载地址").
			WithDetails(map[string]any{"godot_version": godotVersion})
	}
	data, err := s.Client.DownloadBytes(ctx, entry.DownloadURL)
	if err != nil {
		return Result{}, err
	}
	hash := canonical.HashFileBytes(data)
	if entry.SHA256 != "" && !strings.EqualFold(hash, entry.SHA256) {
		return Result{}, apierr.New(apierr.CodeUpstreamFailure, "AAR SHA256 校验失败").
			WithDetails(map[string]any{"expected": entry.SHA256, "actual": hash})
	}
	cachePath := filepath.Join(s.cacheDir(), godotVersion, "game_arena_bridge-release.aar")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "create aar cache dir failed")
	}
	if err := os.WriteFile(cachePath, data, 0o644); err != nil {
		return Result{}, apierr.Wrap(err, apierr.CodeUnavailable, "write aar cache failed")
	}
	if err := Assemble(projectRoot, cachePath); err != nil {
		return Result{}, err
	}
	return Result{
		GodotVersion: godotVersion,
		AARVersion:   entry.AARVersion,
		SHA256:       hash,
		CachePath:    cachePath,
		Assembled:    true,
	}, nil
}

// Assemble 把缓存的 fat AAR 装配进工程：复制 AAR、由模板生成 .gdap、启用导出预设插件。
func Assemble(projectRoot, aarPath string) error {
	data, err := os.ReadFile(aarPath)
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "read cached aar failed")
	}
	pluginDir := filepath.Join(projectRoot, "addons", "game_arena_bridge")
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "create plugin dir failed")
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "game_arena_bridge-release.aar"), data, 0o644); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "write aar into project failed")
	}
	gdap, err := templates.FS.ReadFile("game_arena_bridge.gdap.template")
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "read gdap template failed")
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "game_arena_bridge.gdap"), gdap, 0o644); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "write gdap failed")
	}
	// Godot 4.5 的 v1 插件从 android/plugins/ 扫描、从 manifest meta-data 注册，
	// 并把 gdap 复制进 android/plugin_assets 作 APK assets 兜底。
	if err := godotenv.EnsureBridgePluginFiles(projectRoot); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "install bridge plugin files failed")
	}
	// 构建模板可能在首次构建时才安装；已存在时立即打补丁，否则由 localbuild 在构建前补。
	if err := godotenv.ApplyBridgeBuildCompat(projectRoot); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "apply bridge build compat failed")
	}
	if err := enableAndroidPluginPreset(projectRoot); err != nil {
		return err
	}
	if err := scaffold.RegisterManaged(projectRoot, []string{
		"addons/game_arena_bridge/game_arena_bridge-release.aar",
		"addons/game_arena_bridge/game_arena_bridge.gdap",
		"android/plugins/game_arena_bridge-release.aar",
		"android/plugins/game_arena_bridge.gdap",
		"android/plugin_assets/game_arena_bridge.gdap",
		"export_presets.cfg",
	}); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "register managed aar files failed")
	}
	return nil
}

var presetHeaderRe = regexp.MustCompile(`^\[preset\.(\d+)\]$`)

// enableAndroidPluginPreset 在 Android 预设 options 段启用 Gradle 构建与桥接插件。
// 移植 runner 的 enableAndroidPlugin 语义（含注释行取消注释与缺行插入），
// 不依赖外部环境变量门，本地化时内置化。
func enableAndroidPluginPreset(projectRoot string) error {
	presetPath := filepath.Join(projectRoot, "export_presets.cfg")
	data, err := os.ReadFile(presetPath)
	if err != nil {
		return apierr.Invalid("缺少 export_presets.cfg，无法装配 AAR 插件")
	}
	next := enableAndroidPlugin(string(data))
	if next == string(data) {
		// 预设已启用或找不到 Android 预设：找不到返回错误，已启用则无变化放行。
		if !strings.Contains(next, "plugins/GameArenaBridge=true") {
			return apierr.Invalid("export_presets.cfg 中未找到 Android 预设")
		}
		return nil
	}
	return os.WriteFile(presetPath, []byte(next), 0o644)
}

func enableAndroidPlugin(content string) string {
	lines := strings.Split(content, "\n")
	androidIndex := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := presetHeaderRe.FindStringSubmatch(trimmed); m != nil {
			_ = m
			continue
		}
		if trimmed == `platform="Android"` {
			// 回找所属 preset 序号。
			for j := i; j >= 0; j-- {
				if m := presetHeaderRe.FindStringSubmatch(strings.TrimSpace(lines[j])); m != nil {
					androidIndex = atoi(m[1])
					break
				}
			}
			break
		}
	}
	if androidIndex < 0 {
		return content
	}
	optionsHeader := "[preset." + itoa(androidIndex) + ".options]"
	optionsStart := -1
	for i, line := range lines {
		if strings.TrimSpace(line) == optionsHeader {
			optionsStart = i
			break
		}
	}
	if optionsStart < 0 {
		return content
	}
	wanted := []string{"gradle_build/use_gradle_build=true", "plugins/GameArenaBridge=true"}
	present := map[string]bool{}
	optionsEnd := len(lines)
	for i := optionsStart + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "[") {
			optionsEnd = i
			break
		}
		// 旧版装配把插件键写成 gdap 文件名，Godot 只认插件名，需迁移成 plugins/GameArenaBridge。
		if trimmed == ";   plugins/game_arena_bridge=true" || trimmed == "plugins/game_arena_bridge=true" {
			lines[i] = "plugins/GameArenaBridge=true"
			present["plugins/GameArenaBridge=true"] = true
			continue
		}
		for _, key := range wanted {
			if trimmed == ";   "+key {
				lines[i] = key
				present[key] = true
			} else if trimmed == key {
				present[key] = true
			}
		}
	}
	missing := []string{}
	for _, key := range wanted {
		if !present[key] {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		lines = append(lines[:optionsEnd], append(missing, lines[optionsEnd:]...)...)
	}
	return strings.Join(lines, "\n")
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + int(r-'0')
	}
	return n
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}
