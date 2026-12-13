package godotenv

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// VersionOf 返回指定 Godot 二进制的解析版本号（x.y.z），探测失败为空串。
func VersionOf(bin string) string {
	if bin == "" {
		return ""
	}
	return parseVersion(probeVersion(bin))
}

// AndroidSourceZip 返回指定 Godot 版本的 android_source.zip 路径（导出模板目录约定）。
func AndroidSourceZip(version string) string {
	dir := exportTemplatesDir(version)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "android_source.zip")
}

// EnsureAndroidBuildTemplate 确保项目装有 Android 构建模板，与 Godot 编辑器
// “Install Android Build Template” 同款布局（Godot 4.x 约定）：android/build/
// 为 Gradle 工程根（需 build.gradle），内含 .gdignore 隔离编辑器文件扫描，
// 父目录 android/.build_version 标记模板版本（完整版本串，如 4.5.1.stable），
// 导出时 Godot 会校验该标记与当前引擎版本一致。
// 已就位且标记匹配时不重装，但仍确保 gradle.properties 禁用 daemon（见
// ensureGradleDaemonOff）；来源 zip 缺失返回错误。
func EnsureAndroidBuildTemplate(projectDir, version string) error {
	if version == "" {
		return fmt.Errorf("godot version unknown, cannot locate android build template")
	}
	// GODOT_VERSION_FULL_CONFIG 即导出模板目录名后缀（<version>.stable），
	// 也是 .build_version 标记期望的内容。
	want := version + ".stable"
	buildDir := filepath.Join(projectDir, "android", "build")
	marker := filepath.Join(projectDir, "android", ".build_version")
	if exists(filepath.Join(buildDir, "build.gradle")) {
		if data, err := os.ReadFile(marker); err == nil && strings.TrimSpace(string(data)) == want {
			return ensureGradleDaemonOff(buildDir)
		}
	}
	zipPath := AndroidSourceZip(version)
	if zipPath == "" || !exists(zipPath) {
		return fmt.Errorf("android build template source not found at %q; install Godot export templates for %s first", zipPath, version)
	}
	if err := extractZip(zipPath, buildDir); err != nil {
		return fmt.Errorf("install android build template: %w", err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, ".gdignore"), []byte("\n"), 0o644); err != nil {
		return fmt.Errorf("write android build .gdignore: %w", err)
	}
	if err := os.WriteFile(marker, []byte(want+"\n"), 0o644); err != nil {
		return fmt.Errorf("write android build .build_version: %w", err)
	}
	return ensureGradleDaemonOff(buildDir)
}

// ensureGradleDaemonOff 在模板 gradle.properties 中禁用 Gradle daemon。
// Godot 在 Windows 下以管道读取 gradlew 输出，daemon 进程会继承并长期持有
// 管道写端，导致导出完成（APK 已落盘）后 Godot 等不到 EOF 而无法退出，
// 实测挂死至 10 分钟导出超时。禁用后由 gradlew 进程自身执行构建并退出，
// 管道随之关闭，管线可正常回收。属性后写者优先，文件末尾追加可覆盖在前声明。
func ensureGradleDaemonOff(buildDir string) error {
	propsPath := filepath.Join(buildDir, "gradle.properties")
	data, err := os.ReadFile(propsPath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read gradle.properties: %w", err)
	}
	if strings.Contains(string(data), "org.gradle.daemon=false") {
		return nil
	}
	content := string(data)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += "# arena-toolkit: disable Gradle daemon so Godot on Windows can exit after export (daemon holds the stdout pipe open)\norg.gradle.daemon=false\n"
	if err := os.WriteFile(propsPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write gradle.properties: %w", err)
	}
	return nil
}

// extractZip 把 zip 全部条目解压到 destDir，拒绝路径逃逸条目。
func extractZip(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()
	destAbs, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	for _, f := range r.File {
		target := filepath.Join(destAbs, f.Name)
		rel, err := filepath.Rel(destAbs, target)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("zip entry escapes destination: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		w, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(w, rc)
		closeErr := w.Close()
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}
