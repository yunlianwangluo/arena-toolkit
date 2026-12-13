package localbuild_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/localbuild"
	"github.com/gamearena/arena-toolkit/internal/testfake"
)

const testPresets = `[preset.0]
name="Web"
platform="Web"

[preset.1]
name="Android"
platform="Android"

[preset.1.options]
keystore/release="__KEYSTORE_RELEASE__"
keystore/release_user="__KEYSTORE_RELEASE_USER__"
keystore/release_password="__KEYSTORE_RELEASE_PASSWORD__"

[preset.2]
name="Linux/X11"
platform="Linux/X11"

[preset.3]
name="Windows Desktop"
platform="Windows Desktop"

[preset.4]
name="macOS"
platform="macOS"
`

func writeProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "export_presets.cfg"), []byte(testPresets), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "project.godot"), []byte("config_version=5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestExportWeb(t *testing.T) {
	root := writeProject(t)
	exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
	result, err := exporter.Export(context.Background(), root, "web", filepath.Join(root, "out", "web"))
	if err != nil {
		t.Fatalf("export web: %v", err)
	}
	if result.Preset != "Web" || result.SHA256 == "" || !strings.HasSuffix(result.OutputPath, "index.html") {
		t.Fatalf("unexpected result: %+v", result)
	}
	data, _ := os.ReadFile(result.OutputPath)
	if !strings.Contains(string(data), "preset=Web") {
		t.Fatalf("output should record preset, got %q", data)
	}
}

// 本机试玩目标（windows/macos/linux）应产出宿主可直接运行/打开的单文件产物名。
func TestExportHostTargets(t *testing.T) {
	cases := []struct {
		target string
		preset string
		suffix string
	}{
		{"windows", "Windows Desktop", "game.exe"},
		{"macos", "macOS", "game.zip"},
		{"linux", "Linux/X11", "game.x86_64"},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			root := writeProject(t)
			exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
			result, err := exporter.Export(context.Background(), root, tc.target, filepath.Join(root, "out", tc.target))
			if err != nil {
				t.Fatalf("export %s: %v", tc.target, err)
			}
			if result.Preset != tc.preset || !strings.HasSuffix(result.OutputPath, tc.suffix) {
				t.Fatalf("unexpected result for %s: %+v", tc.target, result)
			}
		})
	}
	if got := localbuild.HostTarget(); got != "windows" && got != "macos" && got != "linux" {
		t.Fatalf("host target = %q", got)
	}
}

func TestExportAndroidKeystoreReplaceAndRestore(t *testing.T) {
	root := writeProject(t)
	keystore := filepath.Join(root, "release.keystore")
	if err := os.WriteFile(keystore, []byte("fake-keystore"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARENA_KEYSTORE_PATH", keystore)
	t.Setenv("ARENA_KEYSTORE_ALIAS", "release")
	t.Setenv("ARENA_KEYSTORE_PASSWORD", "s3cret")
	t.Setenv("ARENA_APKSIGNER_BIN", testfake.Apksigner(t))

	exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
	result, err := exporter.Export(context.Background(), root, "android", filepath.Join(root, "out", "android"))
	if err != nil {
		t.Fatalf("export android: %v", err)
	}
	if result.CertSHA256 != "AA:BB:CC:DD" {
		t.Fatalf("cert fingerprint got %q", result.CertSHA256)
	}
	// 导出期间占位符已被真实材料替换（假 Godot 把预设内容写进产物）。
	apk, _ := os.ReadFile(result.OutputPath)
	exported := string(apk)
	escapedKeystore := strings.ReplaceAll(keystore, "\\", "\\\\")
	if strings.Contains(exported, "__KEYSTORE") {
		t.Fatalf("keystore placeholders left during export: %q", exported)
	}
	if !strings.Contains(exported, "keystore/release=\""+escapedKeystore+"\"") {
		t.Fatalf("keystore path not substituted (escaped): %q", exported)
	}
	if !strings.Contains(exported, "keystore/release_user=\"release\"") || !strings.Contains(exported, "keystore/release_password=\"s3cret\"") {
		t.Fatalf("keystore user/password not substituted cleanly: %q", exported)
	}
	// 导出后预设文件还原为占位符，口令不落工程。
	preset, _ := os.ReadFile(filepath.Join(root, "export_presets.cfg"))
	if !strings.Contains(string(preset), "__KEYSTORE_RELEASE__") {
		t.Fatalf("preset not restored after export:\n%s", preset)
	}
	if strings.Contains(string(preset), "s3cret") {
		t.Fatal("keystore password leaked into preset file")
	}
}

func TestExportAndroidWithoutKeystoreFails(t *testing.T) {
	root := writeProject(t)
	t.Setenv("ARENA_KEYSTORE_PATH", "")
	exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
	_, err := exporter.Export(context.Background(), root, "android", filepath.Join(root, "out"))
	if err == nil {
		t.Fatal("expected unavailable without keystore")
	}
	if ae, ok := err.(*apierr.Error); !ok || ae.Code != apierr.CodeUnavailable {
		t.Fatalf("expected unavailable code, got %v", err)
	}
	if _, err := exporter.Export(context.Background(), root, "ios", filepath.Join(root, "out")); err == nil {
		t.Fatal("expected invalid for unknown target")
	}
}

func TestExportReturnsDespiteStdoutHolderChild(t *testing.T) {
	// 复刻 Gradle daemon 继承 stdout 的场景：假 Godot 派生持有 stdout 的子进程
	// （驻留 30 秒）后立即退出。导出走真实子进程路径（不注入 RunExport），
	// 若输出走管道会等子进程结束才返回；走文件重定向应立即返回。
	t.Setenv("FAKE_GODOT_HOLD_STDOUT", "1")
	root := writeProject(t)
	exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
	start := time.Now()
	if _, err := exporter.Export(context.Background(), root, "web", filepath.Join(root, "out")); err != nil {
		t.Fatalf("export web with stdout holder child: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("export blocked on stdout holder child for %v (pipe EOF hang)", elapsed)
	}
}

func TestExportAndroidGradleRequiresEtc2(t *testing.T) {
	root := writeProject(t)
	// 启用 Gradle 构建但 project.godot 未开启 ETC2/ASTC：Godot 校验静默失败，
	// 必须在本地拦截为 invalid_argument 而不是放行到导出才挂。
	preset := strings.Replace(testPresets, "keystore/release=", "gradle_build/use_gradle_build=true\nkeystore/release=", 1)
	if err := os.WriteFile(filepath.Join(root, "export_presets.cfg"), []byte(preset), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARENA_KEYSTORE_PATH", filepath.Join(root, "release.keystore"))
	exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
	_, err := exporter.Export(context.Background(), root, "android", filepath.Join(root, "out"))
	if err == nil {
		t.Fatal("expected invalid_argument when etc2 import missing")
	}
	if ae, ok := err.(*apierr.Error); !ok || ae.Code != apierr.CodeInvalidArgument {
		t.Fatalf("expected invalid_argument, got %v", err)
	}
}

func TestExportAndroidGradleEnsuresTemplate(t *testing.T) {
	testfake.SeedAndroidSourceZip(t)
	root := writeProject(t)
	preset := strings.Replace(testPresets, "keystore/release=", "gradle_build/use_gradle_build=true\nkeystore/release=", 1)
	if err := os.WriteFile(filepath.Join(root, "export_presets.cfg"), []byte(preset), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "project.godot"), []byte("config_version=5\n\n[rendering]\n\ntextures/vram_compression/import_etc2_astc=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keystore := filepath.Join(root, "release.keystore")
	if err := os.WriteFile(keystore, []byte("fake-keystore"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARENA_KEYSTORE_PATH", keystore)
	t.Setenv("ARENA_KEYSTORE_ALIAS", "release")
	t.Setenv("ARENA_KEYSTORE_PASSWORD", "s3cret")
	t.Setenv("ARENA_APKSIGNER_BIN", testfake.Apksigner(t))
	exporter := &localbuild.Exporter{GodotBin: testfake.Godot(t)}
	if _, err := exporter.Export(context.Background(), root, "android", filepath.Join(root, "out")); err != nil {
		t.Fatalf("export android with gradle template ensure: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "android", "build", "build.gradle")); err != nil {
		t.Fatalf("android build template not installed: %v", err)
	}
	marker, err := os.ReadFile(filepath.Join(root, "android", ".build_version"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(marker)) != "4.5.1.stable" {
		t.Fatalf("unexpected .build_version marker: %q", marker)
	}
	if _, err := os.Stat(filepath.Join(root, "android", "build", ".gdignore")); err != nil {
		t.Fatalf("android build .gdignore missing: %v", err)
	}
	props, err := os.ReadFile(filepath.Join(root, "android", "build", "gradle.properties"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(props), "org.gradle.daemon=false") {
		t.Fatalf("gradle daemon not disabled in template:\n%s", props)
	}
}

func TestHashProjectTreeStableAndSensitive(t *testing.T) {
	root := writeProject(t)
	h1, err := localbuild.HashProjectTree(root)
	if err != nil {
		t.Fatal(err)
	}
	h2, _ := localbuild.HashProjectTree(root)
	if h1 != h2 {
		t.Fatalf("tree hash unstable: %s vs %s", h1, h2)
	}
	if err := os.WriteFile(filepath.Join(root, "extra.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h3, _ := localbuild.HashProjectTree(root)
	if h3 == h1 {
		t.Fatal("tree hash should change when a file is added")
	}
}
