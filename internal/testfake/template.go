package testfake

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

// SeedAndroidSourceZip 在临时 APPDATA/HOME 下按三平台约定布局种子化假
// android_source.zip（仅含最小 build.gradle/settings.gradle 条目），
// 使 godotenv 的 Android 构建模板安装在任意机器测试环境可用。
func SeedAndroidSourceZip(t testing.TB) {
	t.Helper()
	root := t.TempDir()
	layouts := []string{
		filepath.Join(root, "Godot", "export_templates", "4.5.1.stable", "android_source.zip"),
		filepath.Join(root, ".local", "share", "godot", "export_templates", "4.5.1.stable", "android_source.zip"),
		filepath.Join(root, "Library", "Application Support", "Godot", "export_templates", "4.5.1.stable", "android_source.zip"),
	}
	for _, zipPath := range layouts {
		if err := os.MkdirAll(filepath.Dir(zipPath), 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		zw := zip.NewWriter(f)
		for _, name := range []string{"build.gradle", "settings.gradle", "gradle.properties"} {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte("// fake template\n")); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("APPDATA", root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
}
