package localbuild

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/godotenv"
)

// ensureAndroidTemplate 确保项目装有 Godot Android 构建模板（仅 Gradle 构建需要），
// 模板就位后立即补桥接 AAR 的 Godot 4.5 兼容补丁（kotlin-stdlib 排除、gdap 目录、manifest 注册）。
func (e *Exporter) ensureAndroidTemplate(projectDir string) error {
	ensure := e.EnsureTemplate
	if ensure == nil {
		ensure = godotenv.EnsureAndroidBuildTemplate
	}
	version := godotenv.VersionOf(e.GodotBin)
	if err := ensure(projectDir, version); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "ensure android build template failed").
			WithDetails(map[string]any{
				"hint": "先安装 Godot 导出模板（含 android_source.zip），或在 Godot 编辑器中执行 Project > Install Android Build Template",
			})
	}
	if !godotenv.BridgeAssembled(projectDir) {
		return nil
	}
	if err := godotenv.EnsureBridgePluginFiles(projectDir); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "install bridge plugin files failed")
	}
	if err := godotenv.ApplyBridgeBuildCompat(projectDir); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "apply bridge build compat failed")
	}
	return nil
}

// checkEtc2Import 校验 project.godot 已开启 ETC2/ASTC 纹理导入。
// 该设置缺失时 Godot 的 Android 导出配置校验会静默失败（错误列表为空），
// 提前拦截并给出可操作提示。
func checkEtc2Import(projectDir string) error {
	data, err := os.ReadFile(filepath.Join(projectDir, "project.godot"))
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "read project.godot failed")
	}
	if !strings.Contains(string(data), "import_etc2_astc=true") {
		return apierr.Invalid("project.godot 缺少渲染设置 textures/vram_compression/import_etc2_astc=true：Godot Android 导出校验要求 ETC2/ASTC 纹理导入开启，缺失时会静默失败").
			WithDetails(map[string]any{
				"hint": "在 project.godot 的 [rendering] 段补 textures/vram_compression/import_etc2_astc=true 一行，然后用 Godot 重新导入项目",
			})
	}
	return nil
}
