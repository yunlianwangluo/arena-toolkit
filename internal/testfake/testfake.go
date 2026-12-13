// Package testfake 构建供测试用的假 Godot/apksigner 可执行文件。
// 假 Godot 的行为契约：--version 打印版本；无头导入退出 0（环境变量
// FAKE_GODOT_SCRIPT_ERROR 非空时输出解析错误）；导出把预设名与预设文件内容
// 写进产物文件，以便测试断言占位替换在导出期间生效、导出后还原。
package testfake

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

const godotSource = `package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func main() {
	if os.Getenv("FAKE_GODOT_HOLDER_SLEEP") != "" {
		time.Sleep(30 * time.Second)
		return
	}
	args := os.Args[1:]
	for _, a := range args {
		if a == "--version" {
			fmt.Println("4.5.1.stable.official.fake")
			return
		}
	}
	path := ""
	for i, a := range args {
		if a == "--path" && i+1 < len(args) {
			path = args[i+1]
		}
	}
	for i, a := range args {
		if a == "--export-release" && i+2 < len(args) {
			preset := args[i+1]
			out := args[i+2]
			if os.Getenv("FAKE_GODOT_HOLD_STDOUT") != "" {
				// 复刻 Gradle daemon 继承 stdout：派生持有 stdout 的子进程后不等待。
				child := exec.Command(os.Args[0])
				child.Env = append(os.Environ(), "FAKE_GODOT_HOLDER_SLEEP=1")
				child.Stdout = os.Stdout
				child.Stderr = os.Stderr
				_ = child.Start()
			}
			data, _ := os.ReadFile(path + string(os.PathSeparator) + "export_presets.cfg")
			_ = os.WriteFile(out, []byte("preset="+preset+"\n"+string(data)), 0o644)
			return
		}
	}
	if os.Getenv("FAKE_GODOT_SCRIPT_ERROR") != "" {
		fmt.Println("SCRIPT ERROR: Parse Error: fake parse failure")
		fmt.Println("          at: GDScript::reload (res://scripts/main.gd:1)")
	}
	_ = strings.TrimSpace(path)
}
`

const apksignerSource = `package main

import "fmt"

func main() {
	fmt.Println("Signer #1 certificate SHA-256 digest: AA:BB:CC:DD")
}
`

var (
	godotOnce     sync.Once
	godotPath     string
	apksignerOnce sync.Once
	apksignerPath string
)

// Godot 构建（或复用）假 Godot 可执行文件路径。
func Godot(t testing.TB) string {
	t.Helper()
	godotOnce.Do(func() {
		godotPath = buildFake(t, "fakegodot", godotSource)
	})
	if godotPath == "" {
		t.Skip("fake godot unavailable")
	}
	return godotPath
}

// Apksigner 构建（或复用）假 apksigner 可执行文件路径。
func Apksigner(t testing.TB) string {
	t.Helper()
	apksignerOnce.Do(func() {
		apksignerPath = buildFake(t, "fakeapksigner", apksignerSource)
	})
	if apksignerPath == "" {
		t.Skip("fake apksigner unavailable")
	}
	return apksignerPath
}

func buildFake(t testing.TB, name, source string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "arena-fake-*")
	if err != nil {
		t.Logf("testfake: %v", err)
		return ""
	}
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Logf("testfake: %v", err)
		return ""
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(source), 0o644); err != nil {
		t.Logf("testfake: %v", err)
		return ""
	}
	if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte("module fakebin\n\ngo 1.26.0\n"), 0o644); err != nil {
		t.Logf("testfake: %v", err)
		return ""
	}
	out := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		out += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = srcDir
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Logf("testfake build %s: %v\n%s", name, err, output)
		return ""
	}
	return out
}
