package mcpserver

import (
	"strings"
	"testing"
)

func TestToolRouteBranches(t *testing.T) {
	srv, _ := NewServer(t.TempDir())
	cases := []struct {
		name    string
		request string
		want    string
	}{
		{"游戏开发", "用 Godot 做一款投币街机游戏，需要计分、结算和角色动作素材", "game_software"},
		{"机台硬件设计", "从概念图和效果图设计街机机台结构，用 SolidWorks 出工程图并打样", "arcade_hardware"},
		{"混合需求", "既要做街机游戏玩法和计分，也要设计机台结构、钣金控制面板和工程图", "mixed"},
		{"信息不足", "帮我做个东西", "unknown"},
		{"arcade 不误判 cad", "做一个 arcade 游戏，带 Godot 玩法", "game_software"},
	}
	for _, c := range cases {
		out, err := srv.CallTool("arena.route", map[string]any{"request": c.request})
		if err != nil {
			t.Fatalf("%s: route failed: %v", c.name, err)
		}
		result := out.(map[string]any)
		if result["suggested_branch"] != c.want {
			t.Fatalf("%s: branch = %v, want %s (result=%v)", c.name, result["suggested_branch"], c.want, result)
		}
		if result["must_announce_before_next_action"] != true {
			t.Fatalf("%s: must announce flag missing: %v", c.name, result)
		}
		if tmpl, _ := result["announcement_template"].(string); !strings.Contains(tmpl, "分支") {
			t.Fatalf("%s: announcement template missing branch wording: %q", c.name, tmpl)
		}
	}
}

func TestRouteRequiresRequest(t *testing.T) {
	srv, _ := NewServer(t.TempDir())
	if _, err := srv.CallTool("arena.route", map[string]any{}); err == nil {
		t.Fatal("expected error for missing request")
	}
}

func TestInitializeIncludesBranchInstructions(t *testing.T) {
	if !strings.Contains(branchRoutingInstructions, "arena.route") || !strings.Contains(branchRoutingInstructions, "arcade_hardware") {
		t.Fatalf("initialize instructions missing routing guidance: %q", branchRoutingInstructions)
	}
}
