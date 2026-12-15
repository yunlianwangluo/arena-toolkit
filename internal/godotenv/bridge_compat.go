package godotenv

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 平台桥接 AAR 的插件契约（与 templates/game_arena_bridge.gdap.template 一致）。
const (
	BridgePluginName  = "GameArenaBridge"
	BridgePluginClass = "com.gamearena.bridge.GameArenaBridge"
	BridgeGdapName    = "game_arena_bridge.gdap"
	BridgeAarName     = "game_arena_bridge-release.aar"
	// BridgePluginMetaKey 是 Godot 4.5 GodotPluginRegistry 在 manifest 中识别的 v1 注册键。
	BridgePluginMetaKey = "org.godotengine.plugin.v1.GameArenaBridge"
)

// BridgeAssembled 判断工程是否已装配桥接 AAR（以 addons 下的 AAR 产物体为准）。
func BridgeAssembled(projectDir string) bool {
	_, err := os.Stat(filepath.Join(projectDir, "addons", "game_arena_bridge", BridgeAarName))
	return err == nil
}

// EnsureBridgePluginFiles 把已装配的 addons gdap 与 AAR 本体复制到 Godot v1 插件扫描目录
// android/plugins/（gdap 另复制到 APK assets 兜底目录 android/plugin_assets/）。
// Godot 4.5 按 gdap 的 binary="game_arena_bridge-release.aar" 在 android/plugins/ 加载 AAR 本体，
// 只复制 gdap 会让 APK 继续打包旧 AAR 或找不到插件实现。
// addons 下尚无 gdap 或 AAR（未装配）时静默跳过。
func EnsureBridgePluginFiles(projectDir string) error {
	gdap, err := os.ReadFile(filepath.Join(projectDir, "addons", "game_arena_bridge", BridgeGdapName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read addons gdap: %w", err)
	}
	aar, err := os.ReadFile(filepath.Join(projectDir, "addons", "game_arena_bridge", BridgeAarName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read addons aar: %w", err)
	}
	for _, target := range []struct {
		rel  string
		data []byte
	}{
		{filepath.Join("android", "plugins", BridgeGdapName), gdap},
		{filepath.Join("android", "plugins", BridgeAarName), aar},
		{filepath.Join("android", "plugin_assets", BridgeGdapName), gdap},
	} {
		path := filepath.Join(projectDir, target.rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("create %s dir: %w", target.rel, err)
		}
		if err := os.WriteFile(path, target.data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", target.rel, err)
		}
	}
	return nil
}

// ApplyBridgeBuildCompat 在已安装的 Android 构建模板上补齐 Godot 4.5 运行桥接所需的三处补丁：
//  1. build.gradle 排除 Godot 侧 kotlin-stdlib：AAR 自带 1.8.22，与 Godot 2.1.20 重复类会构建失败；
//  2. build.gradle 的 assets.srcDirs 增加 ../plugin_assets：gdap 进 APK assets 兜底；
//  3. AndroidManifest.xml 增加 v1 插件注册元数据：Godot 4.5 只读 manifest meta-data，不读 assets gdap。
//
// 构建模板尚未安装（android/build 不存在）时跳过并返回 nil——模板由
// EnsureAndroidBuildTemplate 在构建前安装，届时 localbuild 会再次调用本函数。
// 补丁均为幂等写入，已存在时不重复追加。
func ApplyBridgeBuildCompat(projectDir string) error {
	buildDir := filepath.Join(projectDir, "android", "build")
	gradlePath := filepath.Join(buildDir, "build.gradle")
	if _, err := os.Stat(gradlePath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat build.gradle: %w", err)
	}
	if err := patchBuildGradle(gradlePath); err != nil {
		return err
	}
	manifestPath := filepath.Join(buildDir, "AndroidManifest.xml")
	if _, err := os.Stat(manifestPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat AndroidManifest.xml: %w", err)
	}
	return patchManifest(manifestPath)
}

// kotlinExcludeBlock 追加到 build.gradle 末尾（Gradle 在配置阶段统一求值，位置不影响生效；
// 放顶部会误插到 plugins {} 之前导致 Gradle 脚本解析失败，因此固定加末尾，手工装配同样加末尾）。
const kotlinExcludeBlock = `
// arena-toolkit: 排除 Godot 侧 kotlin-stdlib，保留桥接 AAR 自带版本，避免 Duplicate class 冲突。
configurations.all {
    exclude group: 'org.jetbrains.kotlin', module: 'kotlin-stdlib'
    exclude group: 'org.jetbrains.kotlin', module: 'kotlin-stdlib-jdk7'
    exclude group: 'org.jetbrains.kotlin', module: 'kotlin-stdlib-jdk8'
}
`

func patchBuildGradle(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read build.gradle: %w", err)
	}
	content := string(data)
	changed := false
	if !strings.Contains(content, "module: 'kotlin-stdlib'") {
		if !strings.HasSuffix(content, "\n") {
			content += "\n"
		}
		content += kotlinExcludeBlock
		changed = true
	}
	if !strings.Contains(content, "'../plugin_assets'") {
		const oldSrc = "assets.srcDirs = ['assets']"
		const newSrc = "assets.srcDirs = ['assets', '../plugin_assets']"
		if strings.Contains(content, oldSrc) {
			content = strings.Replace(content, oldSrc, newSrc, 1)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write build.gradle: %w", err)
	}
	return nil
}

func patchManifest(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read AndroidManifest.xml: %w", err)
	}
	content := string(data)
	if strings.Contains(content, BridgePluginMetaKey) {
		return nil
	}
	idx := strings.LastIndex(content, "</application>")
	if idx < 0 {
		return nil
	}
	meta := fmt.Sprintf("    <meta-data android:name=\"%s\" android:value=\"%s\" />\n", BridgePluginMetaKey, BridgePluginClass)
	content = content[:idx] + meta + content[idx:]
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write AndroidManifest.xml: %w", err)
	}
	return nil
}
