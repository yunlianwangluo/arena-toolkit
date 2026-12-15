package localcheck_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/internal/localcheck"
	"github.com/gamearena/arena-toolkit/internal/testfake"
)

func writeMinimalProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, content string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("project.godot", "config_version=5\n\n[application]\nrun/main_scene=\"res://main.tscn\"\n\n[autoload]\nGameArenaSerial=\"*res://scripts/serial_bridge.gd\"\n")
	write("main.tscn", "[gd_scene format=3]\n")
	for _, dir := range []string{"scenes", "assets"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("export_presets.cfg", "[preset.0]\nname=\"Android\"\nplatform=\"Android\"\n")
	write("scripts/serial_bridge.gd", "extends Node\n# GameArenaBridge virtual_mcu\n")
	write("scripts/virtual_mcu.gd", "extends Node\n")
	write("addons/game_arena_bridge/game_arena_bridge.gdap", "[config]\n")
	write("addons/game_arena_bridge/game_arena_bridge-release.aar", "fake-aar")
	// aar_fetch 会把 gdap 与 AAR 本体复制到 Godot 4.5 的 v1 插件扫描目录，check 要求同时存在且 AAR 一致。
	write("android/plugins/game_arena_bridge.gdap", "[config]\n")
	write("android/plugins/game_arena_bridge-release.aar", "fake-aar")
	spec := map[string]any{"modules": map[string]any{"local_serial": true}}
	specBytes, _ := json.Marshal(spec)
	specHash, _ := canonical.HashSpecJSON(specBytes)
	specEnv, _ := json.Marshal(map[string]any{"spec_version": 1, "hash": specHash, "spec": spec})
	write(".game-arena/spec.json", string(specEnv))
	resHash, _ := canonical.HashJSON([]byte("[]"))
	resEnv, _ := json.Marshal(map[string]any{"spec_version": 1, "hash": resHash, "items": []any{}})
	write(".game-arena/resources.json", string(resEnv))
	return root
}

func checkByID(checks []localcheck.Check, id string) localcheck.Check {
	for _, c := range checks {
		if c.ID == id {
			return c
		}
	}
	return localcheck.Check{ID: id, Passed: false, Detail: "missing"}
}

func TestLocalCheckAllPass(t *testing.T) {
	root := writeMinimalProject(t)
	runner := localcheck.New(testfake.Godot(t))
	checks := runner.Run(context.Background(), root)
	if !localcheck.AllPassed(checks) {
		t.Fatalf("expected all passed, got %+v", checks)
	}
	if len(checks) != 9 {
		t.Fatalf("expected 9 checks, got %d", len(checks))
	}
}

// TestLocalCheckHasNoSyncHashGate 验证同步哈希不在本地门禁内：spec 内容已改、
// 信封哈希过期（未 push）时 check 仍全过，不设 sync_hashes 项。
// 哈希只在 spec_push 时做乐观并发冲突检测，不拦本地开发与构建。
func TestLocalCheckHasNoSyncHashGate(t *testing.T) {
	root := writeMinimalProject(t)
	env, _ := json.Marshal(map[string]any{
		"spec_version": 1,
		"hash":         "stale-hash-not-matching-content",
		"spec":         map[string]any{"modules": map[string]any{"local_serial": true}, "title": "改过的规格"},
	})
	if err := os.WriteFile(filepath.Join(root, ".game-arena", "spec.json"), env, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := localcheck.New(testfake.Godot(t))
	checks := runner.Run(context.Background(), root)
	for _, c := range checks {
		if c.ID == "sync_hashes" {
			t.Fatalf("sync_hashes gate must not exist: %+v", c)
		}
	}
	if !localcheck.AllPassed(checks) {
		t.Fatalf("stale envelope hash must not fail local check: %+v", checks)
	}
}

func TestLocalCheckLayoutViolation(t *testing.T) {
	root := writeMinimalProject(t)
	write := func(rel, content string) {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("player.gd", "extends Node\n")
	write("level.tscn", "[gd_scene format=3]\n")
	write("hero.png", "not-a-real-png")
	write("scripts/player.gd", "extends Node\n")
	write("assets/hero.png", "not-a-real-png")
	runner := localcheck.New(testfake.Godot(t))
	checks := runner.Run(context.Background(), root)
	c := checkByID(checks, "project_layout")
	if c.Passed {
		t.Fatalf("expected project_layout fail, got %+v", checks)
	}
	for _, want := range []string{"player.gd", "level.tscn", "hero.png", "scripts/player.gd", "assets/hero.png"} {
		if !strings.Contains(c.Detail, want) {
			t.Fatalf("layout detail missing %s: %s", want, c.Detail)
		}
	}
}

func TestLocalCheckLayoutSubdirGrouping(t *testing.T) {
	write := func(t *testing.T, root, rel string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("extends Node\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// ① 同一目录直下超过 8 个用户脚本：未二级分夹判负并给出定位。
	root := writeMinimalProject(t)
	for i := 0; i < 9; i++ {
		write(t, root, "scripts/game/file_"+string(rune('a'+i))+".gd")
	}
	runner := localcheck.New(testfake.Godot(t))
	c := checkByID(runner.Run(context.Background(), root), "project_layout")
	if c.Passed || !strings.Contains(c.Detail, "scripts/game") || !strings.Contains(c.Detail, "超过上限 8") {
		t.Fatalf("expected count violation for scripts/game, got %+v", c)
	}

	// ② UI 与非 UI 混放同一目录判负。
	root = writeMinimalProject(t)
	write(t, root, "scripts/game/hud.gd")
	write(t, root, "scripts/game/player.gd")
	c = checkByID(runner.Run(context.Background(), root), "project_layout")
	if c.Passed || !strings.Contains(c.Detail, "混放 UI 与非 UI") {
		t.Fatalf("expected UI mixing violation, got %+v", c)
	}

	// 合规形态：二级职责分夹后同一目录内职责单一，不误报。
	root = writeMinimalProject(t)
	write(t, root, "scripts/game/gameplay/player.gd")
	write(t, root, "scripts/game/gameplay/hazard.gd")
	write(t, root, "scripts/game/ui/hud.gd")
	write(t, root, "scripts/game/ui/main_menu.gd")
	write(t, root, "scripts/game/core/game_config.gd")
	write(t, root, "scripts/game/data/high_score.gd")
	write(t, root, "scripts/game/presentation/background.gd")
	write(t, root, "scripts/game/presentation/camera_follow.gd")
	c = checkByID(runner.Run(context.Background(), root), "project_layout")
	if !c.Passed {
		t.Fatalf("expected layout pass for grouped dirs, got %+v", c)
	}
}

func TestLocalCheckScriptErrorAndMissingScene(t *testing.T) {
	root := writeMinimalProject(t)
	t.Setenv("FAKE_GODOT_SCRIPT_ERROR", "1")
	runner := localcheck.New(testfake.Godot(t))
	checks := runner.Run(context.Background(), root)
	if c := checkByID(checks, "scripts_parse"); c.Passed {
		t.Fatalf("expected scripts_parse fail, got %+v", checks)
	}
	t.Setenv("FAKE_GODOT_SCRIPT_ERROR", "")
	if err := os.Remove(filepath.Join(root, "main.tscn")); err != nil {
		t.Fatal(err)
	}
	checks = runner.Run(context.Background(), root)
	if c := checkByID(checks, "main_scene"); c.Passed {
		t.Fatalf("expected main_scene fail, got %+v", checks)
	}
	// 无 Godot 时 scripts_parse 给可读失败而非崩溃。
	runnerNoGodot := localcheck.New("")
	checks = runnerNoGodot.Run(context.Background(), root)
	if c := checkByID(checks, "scripts_parse"); c.Passed {
		t.Fatalf("expected scripts_parse fail without godot, got %+v", checks)
	}
}

func TestLocalCheckOrientationConsistency(t *testing.T) {
	writeDisplay := func(t *testing.T, root, width, height, handheld string) {
		t.Helper()
		full := filepath.Join(root, "project.godot")
		data, _ := os.ReadFile(full)
		block := "\n[display]\n\nwindow/size/viewport_width=" + width + "\nwindow/size/viewport_height=" + height + "\nwindow/stretch/mode=\"canvas_items\"\nwindow/stretch/aspect=\"keep\"\nwindow/handheld/orientation=" + handheld + "\n"
		if err := os.WriteFile(full, append(data, block...), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 规格口径缺省时不设门禁：工程缺 [display] 不判负。
	root := writeMinimalProject(t)
	c := checkByID(localcheck.New(testfake.Godot(t)).Run(context.Background(), root), "orientation_consistency")
	if !c.Passed {
		t.Fatalf("expected orientation skip pass without spec orientation: %+v", c)
	}
	// 规格竖屏 + 工程横屏：判负并指出不一致。
	root = writeMinimalProject(t)
	env, _ := json.Marshal(map[string]any{
		"spec_version": 1,
		"hash":         "test",
		"spec":         map[string]any{"modules": map[string]any{"local_serial": true}, "presentation.orientation": "竖屏"},
	})
	if err := os.WriteFile(filepath.Join(root, ".game-arena", "spec.json"), env, 0o644); err != nil {
		t.Fatal(err)
	}
	writeDisplay(t, root, "1280", "720", "0")
	c = checkByID(localcheck.New(testfake.Godot(t)).Run(context.Background(), root), "orientation_consistency")
	if c.Passed || !strings.Contains(c.Detail, "portrait") {
		t.Fatalf("expected orientation mismatch fail for portrait spec vs landscape display: %+v", c)
	}
	// 规格竖屏 + 工程竖屏：通过。
	writeDisplay2 := func() {
		full := filepath.Join(root, "project.godot")
		data, _ := os.ReadFile(full)
		// 把上一次的 display 块整体重写为竖屏（直接重写工程文件更稳，避免重复键叠加）。
		content := "config_version=5\n\n[application]\nrun/main_scene=\"res://main.tscn\"\n\n[autoload]\nGameArenaSerial=\"*res://scripts/serial_bridge.gd\"\n\n[display]\n\nwindow/size/viewport_width=720\nwindow/size/viewport_height=1280\nwindow/stretch/mode=\"canvas_items\"\nwindow/stretch/aspect=\"keep\"\nwindow/handheld/orientation=1\n"
		_ = data
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeDisplay2()
	c = checkByID(localcheck.New(testfake.Godot(t)).Run(context.Background(), root), "orientation_consistency")
	if !c.Passed {
		t.Fatalf("expected orientation pass for portrait spec vs portrait display: %+v", c)
	}
}

func TestLocalCheckAARAssemblyRequiresAARBody(t *testing.T) {
	root := writeMinimalProject(t)
	// 只有 gdap、AAR 本体被删：机检必须判负，不能只看 .gdap 就放行。
	if err := os.Remove(filepath.Join(root, "addons", "game_arena_bridge", "game_arena_bridge-release.aar")); err != nil {
		t.Fatal(err)
	}
	c := checkByID(localcheck.New(testfake.Godot(t)).Run(context.Background(), root), "aar_assembly")
	if c.Passed || !strings.Contains(c.Detail, "AAR 本体缺失") {
		t.Fatalf("expected aar_assembly fail when AAR body missing: %+v", c)
	}
}

func TestLocalCheckAARAssemblyRequiresPluginAARMatch(t *testing.T) {
	root := writeMinimalProject(t)
	// android/plugins 下的 AAR 缺失或与 addons 不一致：说明 Godot 会继续用旧 AAR，机检必须判负。
	pluginAAR := filepath.Join(root, "android", "plugins", "game_arena_bridge-release.aar")
	if err := os.WriteFile(pluginAAR, []byte("stale-aar"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := checkByID(localcheck.New(testfake.Godot(t)).Run(context.Background(), root), "aar_assembly")
	if c.Passed || !strings.Contains(c.Detail, "不一致") {
		t.Fatalf("expected aar_assembly fail when plugin AAR stale: %+v", c)
	}
}
