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
	specHash, _ := canonical.HashValue(spec)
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
