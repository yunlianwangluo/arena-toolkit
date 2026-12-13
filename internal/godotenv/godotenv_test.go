package godotenv

import (
	"os"
	"path/filepath"
	"testing"
)

// seedTemplatesDir 在临时 APPDATA/HOME 下按三平台约定布局建出导出模板目录，
// 并写入给定文件名（空文件即可，探测只看存在性）。
func seedTemplatesDir(t *testing.T, files ...string) {
	t.Helper()
	root := t.TempDir()
	dirs := []string{
		filepath.Join(root, "Godot", "export_templates", "4.5.1.stable"),
		filepath.Join(root, ".local", "share", "godot", "export_templates", "4.5.1.stable"),
		filepath.Join(root, "Library", "Application Support", "Godot", "export_templates", "4.5.1.stable"),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("APPDATA", root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
}

func TestTemplateTargetsWebZip(t *testing.T) {
	// Godot 4.5 导出模板目录中 Web 模板以 web_release.zip 形式存在，
	// 探测必须认 zip 形态，否则环境报告误报 web 不可用。
	seedTemplatesDir(t, "web_release.zip")
	if got := templateTargets("4.5.1"); !got["web"] {
		t.Fatalf("web_release.zip not recognized, targets: %v", got)
	}
}

func TestTemplateTargetsEmpty(t *testing.T) {
	seedTemplatesDir(t)
	if got := templateTargets("4.5.1"); got["web"] || got["android"] || got["arcade"] {
		t.Fatalf("empty templates dir should report all false: %v", got)
	}
}
