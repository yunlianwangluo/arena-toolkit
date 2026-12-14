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

// TestLocalCheckSyncHashesIgnoresDeployFields 验证本地改硬件部署字段（端口/波特率）
// 不触发规格对账红灯：部署真值不进对账哈希，契约面漂移才红。
func TestLocalCheckSyncHashesIgnoresDeployFields(t *testing.T) {
	root := writeMinimalProject(t)
	spec := map[string]any{
		"modules":  map[string]any{"local_serial": true},
		"hardware": map[string]any{"serial": map[string]any{"port": "ttyS0", "baud_rate": 115200}},
	}
	specBytes, _ := json.Marshal(spec)
	specHash, _ := canonical.HashSpecJSON(specBytes)
	write := func() {
		env, _ := json.Marshal(map[string]any{"spec_version": 1, "hash": specHash, "spec": spec})
		if err := os.WriteFile(filepath.Join(root, ".game-arena", "spec.json"), env, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write()
	spec["hardware"].(map[string]any)["serial"] = map[string]any{"port": "ttyS2", "baud_rate": 38400}
	write()
	runner := localcheck.New(testfake.Godot(t))
	checks := runner.Run(context.Background(), root)
	if got := checkByID(checks, "sync_hashes"); !got.Passed {
		t.Fatalf("deploy-only change must keep sync green: %s", got.Detail)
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
