package godotenv

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestApplyBridgeBuildCompat(t *testing.T) {
	root := t.TempDir()
	buildDir := filepath.Join(root, "android", "build")
	gradle := filepath.Join(buildDir, "build.gradle")
	writeTestFile(t, gradle, "plugins {\n    id 'com.android.application'\n}\n\nandroid {\n    sourceSets {\n        main {\n            assets.srcDirs = ['assets']\n        }\n    }\n}\n")
	manifest := filepath.Join(buildDir, "AndroidManifest.xml")
	writeTestFile(t, manifest, "<manifest>\n    <application android:label=\"Game\">\n    </application>\n</manifest>\n")

	// 连续两次调用验证幂等：不得重复追加补丁。
	for i := 0; i < 2; i++ {
		if err := ApplyBridgeBuildCompat(root); err != nil {
			t.Fatalf("apply #%d: %v", i, err)
		}
	}

	gradleData := readTestFile(t, gradle)
	if got := strings.Count(gradleData, "module: 'kotlin-stdlib'"); got != 1 {
		t.Fatalf("kotlin exclusion count = %d, want 1\n%s", got, gradleData)
	}
	// configurations 块必须位于 plugins 块之后，否则 Gradle 脚本解析失败。
	if strings.Index(gradleData, "configurations.all") < strings.Index(gradleData, "plugins {") {
		t.Fatalf("configurations.all inserted before plugins block:\n%s", gradleData)
	}
	if !strings.Contains(gradleData, "assets.srcDirs = ['assets', '../plugin_assets']") {
		t.Fatalf("assets.srcDirs not extended:\n%s", gradleData)
	}

	manifestData := readTestFile(t, manifest)
	if got := strings.Count(manifestData, BridgePluginMetaKey); got != 1 {
		t.Fatalf("meta-data count = %d, want 1\n%s", got, manifestData)
	}
	if strings.Index(manifestData, BridgePluginMetaKey) > strings.Index(manifestData, "</application>") {
		t.Fatalf("meta-data must be inside <application>:\n%s", manifestData)
	}
}

func TestApplyBridgeBuildCompatSkipsWithoutTemplate(t *testing.T) {
	root := t.TempDir()
	if err := ApplyBridgeBuildCompat(root); err != nil {
		t.Fatalf("missing template should be skipped, got %v", err)
	}
}

func TestEnsureBridgePluginFiles(t *testing.T) {
	root := t.TempDir()
	// 未装配 AAR/gdap 时静默跳过，不创建目录。
	if err := EnsureBridgePluginFiles(root); err != nil {
		t.Fatalf("no gdap should be skipped, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "android", "plugins")); !os.IsNotExist(err) {
		t.Fatalf("android/plugins should not exist before assembly")
	}
	writeTestFile(t, filepath.Join(root, "addons", "game_arena_bridge", BridgeGdapName), "[config]\n")
	if err := EnsureBridgePluginFiles(root); err != nil {
		t.Fatalf("missing aar should be skipped, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "android", "plugins")); !os.IsNotExist(err) {
		t.Fatalf("android/plugins should not exist until both gdap and aar exist")
	}
	writeTestFile(t, filepath.Join(root, "addons", "game_arena_bridge", BridgeAarName), "fake-aar")
	if err := EnsureBridgePluginFiles(root); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		filepath.Join("android", "plugins", BridgeGdapName),
		filepath.Join("android", "plugins", BridgeAarName),
		filepath.Join("android", "plugin_assets", BridgeGdapName),
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("%s missing: %v", rel, err)
		}
	}
	if got := readTestFile(t, filepath.Join(root, "android", "plugins", BridgeAarName)); got != "fake-aar" {
		t.Fatalf("android/plugins aar content = %q, want fake-aar", got)
	}
}
