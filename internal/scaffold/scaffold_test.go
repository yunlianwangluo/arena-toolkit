package scaffold_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/scaffold"
)

func TestWriteScaffold(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := filepath.Join(t.TempDir(), "game")
	result, err := scaffold.Write(scaffold.Options{
		Root: root, ProjectName: "测试游戏", LocalSerial: true, CloudTunnel: true,
	})
	if err != nil {
		t.Fatalf("write scaffold: %v", err)
	}
	for _, rel := range []string{
		"project.godot", "scenes/main.tscn", "AGENTS.md", "SKILL.md", "export_presets.cfg",
		"scripts/serial_bridge.gd", "scripts/virtual_mcu.gd", "scripts/cloud_tunnel.gd",
		"scripts/cutscene/cutscene_player.gd",
		"scripts/serial_config.json", "scripts/cloud_tunnel_config.json",
		".game-arena/spec.json", ".game-arena/resources.json",
		".game-arena/platform-manifest.json", ".gitignore",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("missing scaffold file %s: %v", rel, err)
		}
	}
	skill, _ := os.ReadFile(filepath.Join(root, "SKILL.md"))
	for _, want := range []string{"需求与内容确认", "玩法规则", "操作控制", "数值口径", "内容清单", "与用户沟通口径", "禁止把内部参数名", "常见故障排查", "版本与事实注记", "固定屏幕", "hardware.touchscreen", "adb"} {
		if !strings.Contains(string(skill), want) {
			t.Fatalf("SKILL.md missing game content confirmation gate %q", want)
		}
	}
	agents, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	for _, want := range []string{"玩法规则/操作控制", "数值口径", "而非仅确认硬参数", "输入系统", "固定屏幕", "性能预算", "导出包烟测", "adb", "non_touch"} {
		if !strings.Contains(string(agents), want) {
			t.Fatalf("AGENTS.md missing game content review checkpoint %q", want)
		}
	}
	ignore, _ := os.ReadFile(filepath.Join(root, ".gitignore"))
	for _, want := range []string{".game-arena/ui-mockups/", ".game-arena/3d-src/", ".game-arena/screenshots/", ".game-arena/tmp/"} {
		if !strings.Contains(string(ignore), want) {
			t.Fatalf(".gitignore missing %s:\n%s", want, ignore)
		}
	}
	project, _ := os.ReadFile(filepath.Join(root, "project.godot"))
	if !strings.Contains(string(project), "GameArenaSerial=") || !strings.Contains(string(project), "GameArenaCloudTunnel=") {
		t.Fatalf("autoload registrations missing:\n%s", project)
	}
	// 缺省方向横屏落盘 [display] 1280x720/orientation=0（未显式确认时的兜底）。
	for _, want := range []string{"window/size/viewport_width=1280", "window/size/viewport_height=720", "window/handheld/orientation=0"} {
		if !strings.Contains(string(project), want) {
			t.Fatalf("default landscape display missing %s:\n%s", want, project)
		}
	}
	serial, _ := os.ReadFile(filepath.Join(root, "scripts", "serial_config.json"))
	var serialCfg map[string]any
	if err := json.Unmarshal(serial, &serialCfg); err != nil {
		t.Fatalf("serial config invalid: %v", err)
	}
	if serialCfg["baud_rate"] == nil || serialCfg["port"] == nil {
		t.Fatalf("serial defaults missing: %v", serialCfg)
	}

	manifestData, _ := os.ReadFile(filepath.Join(root, ".game-arena", "platform-manifest.json"))
	var manifest struct {
		Files []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"files"`
	}
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	foundSerial := false
	for _, f := range manifest.Files {
		if f.Path == "scripts/serial_bridge.gd" && f.SHA256 != "" {
			foundSerial = true
		}
	}
	if !foundSerial {
		t.Fatalf("manifest missing serial_bridge.gd entry: %+v", manifest.Files)
	}

	if !result.GitInitialized {
		t.Fatal("expected git initialized on fresh dir")
	}
	log, err := exec.Command("git", "-C", root, "log", "--oneline").Output()
	if err != nil || !strings.Contains(string(log), "arena: init scaffold") {
		t.Fatalf("initial commit missing: %v %s", err, log)
	}
	if len(result.Files) == 0 {
		t.Fatal("result files empty")
	}
}

func TestWriteScaffoldPortraitOrientation(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := filepath.Join(t.TempDir(), "game")
	result, err := scaffold.Write(scaffold.Options{
		Root: root, ProjectName: "竖屏游戏", Orientation: "竖屏", LocalSerial: false, CloudTunnel: false,
	})
	if err != nil {
		t.Fatalf("write scaffold portrait: %v", err)
	}
	if result.Orientation != "portrait" {
		t.Fatalf("orientation got %q want portrait", result.Orientation)
	}
	project, _ := os.ReadFile(filepath.Join(root, "project.godot"))
	for _, want := range []string{"window/size/viewport_width=720", "window/size/viewport_height=1280", "window/handheld/orientation=1"} {
		if !strings.Contains(string(project), want) {
			t.Fatalf("portrait display missing %s:\n%s", want, project)
		}
	}
	if _, err := scaffold.Write(scaffold.Options{
		Root: filepath.Join(t.TempDir(), "bad"), ProjectName: "坏方向", Orientation: "diagonal", LocalSerial: false, CloudTunnel: false,
	}); err == nil {
		t.Fatal("expected invalid orientation to be rejected")
	}
}
