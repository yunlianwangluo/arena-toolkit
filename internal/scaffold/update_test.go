package scaffold_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/scaffold"
)

func TestUpdateRespectsUserEdits(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	if _, err := scaffold.Write(scaffold.Options{Root: root, ProjectName: "upd", LocalSerial: true}); err != nil {
		t.Fatalf("scaffold write: %v", err)
	}
	// 用户改 AGENTS.md（应记冲突且不覆盖）、删 SKILL.md（应记缺失且不复活）。
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("user edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	// 把骨架改回旧内容并登记其哈希，模拟模板已升级的可更新文件。
	skel := filepath.Join(root, "scripts", "serial_bridge.gd")
	if err := os.WriteFile(skel, []byte("old skeleton\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.RegisterManaged(root, []string{"scripts/serial_bridge.gd"}); err != nil {
		t.Fatal(err)
	}

	res, err := scaffold.Update(root)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	contains := func(list []string, want string) bool {
		for _, s := range list {
			if s == want {
				return true
			}
		}
		return false
	}
	if !contains(res.Conflicts, "AGENTS.md") {
		t.Fatalf("AGENTS.md user edit not reported as conflict: %+v", res)
	}
	if !contains(res.Missing, "SKILL.md") {
		t.Fatalf("deleted SKILL.md not reported missing: %+v", res)
	}
	if !contains(res.Updated, "scripts/serial_bridge.gd") {
		t.Fatalf("stale skeleton not updated: %+v", res)
	}
	agents, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if string(agents) != "user edit\n" {
		t.Fatalf("user edit was overwritten: %q", agents)
	}
	updated, _ := os.ReadFile(skel)
	if string(updated) == "old skeleton\n" || !strings.Contains(string(updated), "extends Node") {
		t.Fatalf("skeleton not refreshed from template")
	}
	if _, err := os.Stat(filepath.Join(root, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("deleted SKILL.md must not be resurrected, stat err=%v", err)
	}
	// 过场视频骨架属平台受管刷新清单：模板升级后应能随 arena update 刷新。
	cutscene := filepath.Join(root, "scripts", "cutscene", "cutscene_player.gd")
	if err := os.WriteFile(cutscene, []byte("old cutscene skeleton\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffold.RegisterManaged(root, []string{"scripts/cutscene/cutscene_player.gd"}); err != nil {
		t.Fatal(err)
	}
	res, err = scaffold.Update(root)
	if err != nil {
		t.Fatalf("update cutscene: %v", err)
	}
	if !contains(res.Updated, "scripts/cutscene/cutscene_player.gd") {
		t.Fatalf("stale cutscene_player.gd not updated: %+v", res)
	}
	updatedCutscene, _ := os.ReadFile(cutscene)
	if !strings.Contains(string(updatedCutscene), "class_name CutscenePlayer") {
		t.Fatalf("cutscene_player.gd not refreshed from template")
	}
}
