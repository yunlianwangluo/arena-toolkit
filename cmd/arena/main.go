// arena CLI：调试与人工入口（同二进制子命令，仅调试用，不作为 Agent 接入路径）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/install"
	"github.com/gamearena/arena-toolkit/internal/mcpserver"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "mcp":
		runMCP()
	case "route":
		runTool("arena.route", parseKVArgs(os.Args[2:]))
	case "hardware-init":
		runTool("arena.hardware_init", parseKVArgs(os.Args[2:]))
	case "share-model":
		runTool("arena.share_model", parseKVArgs(os.Args[2:]))
	case "check":
		runJobTool("arena.check", parseKVArgs(os.Args[2:]))
	case "build":
		args := parseKVArgs(os.Args[2:])
		if targets := os.Getenv("ARENA_CLI_TARGETS"); targets != "" {
			args["targets"] = splitCSV(targets)
		}
		runJobTool("arena.build", args)
	case "rules":
		runTool("arena.rules", parseKVArgs(os.Args[2:]))
	case "init":
		runTool("arena.init", parseKVArgs(os.Args[2:]))
	case "share":
		runTool("arena.share_web", parseKVArgs(os.Args[2:]))
	case "update":
		runTool("arena.update", parseKVArgs(os.Args[2:]))
	case "install":
		runInstall(os.Args[2:])
	case "version":
		fmt.Println("arena-toolkit 0.1.0")
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: arena <mcp|route|hardware-init|share-model|check|build|rules|init|share|update|install --client <claude-code|codex|cursor|trae>|version>")
}

func newServer() *mcpserver.Server {
	server, err := mcpserver.NewServer(os.Getenv("ARENA_PROJECT_ROOT"))
	if err != nil {
		fatal(err)
	}
	return server
}

func runMCP() {
	server := newServer()
	if err := server.Run(os.Stdin, os.Stdout); err != nil {
		fatal(err)
	}
}

func runTool(name string, args map[string]any) {
	result, err := newServer().CallTool(name, args)
	if err != nil {
		fatal(err)
	}
	printJSON(result)
}

// runJobTool 调用长任务工具并轮询到终态（CLI 便利语义，MCP 本身异步）。
func runJobTool(name string, args map[string]any) {
	server := newServer()
	started, err := server.CallTool(name, args)
	if err != nil {
		fatal(err)
	}
	jobID, _ := started.(map[string]any)["job_id"].(string)
	if jobID == "" {
		printJSON(started)
		return
	}
	root := stringArg(args, "project_root", server.Root)
	for {
		status, err := server.CallTool("arena.jobs_status", map[string]any{"job_id": jobID, "project_root": root})
		if err != nil {
			fatal(err)
		}
		job, _ := status.(map[string]any)
		state, _ := job["state"].(string)
		if state == "succeeded" || state == "failed" || state == "timeout" {
			printJSON(status)
			if state != "succeeded" {
				os.Exit(1)
			}
			// check 场景：job 成功但 checks 未全过时退出码须非零。
			if name == "arena.check" {
				if result, ok := job["result"].(map[string]any); ok {
					if passed, ok := result["passed"].(bool); ok && !passed {
						os.Exit(1)
					}
				}
			}
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func runInstall(argv []string) {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	clientName := fs.String("client", "", "client: claude-code|codex|cursor|trae")
	bin := fs.String("bin", "", "arena-mcp binary path (default: sibling of arena)")
	_ = fs.Parse(argv)
	if *clientName == "" {
		fatal(fmt.Errorf("--client is required"))
	}
	mcpBinary := *bin
	if mcpBinary == "" {
		self, err := os.Executable()
		if err != nil {
			fatal(err)
		}
		name := "arena-mcp"
		if strings.HasSuffix(strings.ToLower(self), ".exe") {
			name += ".exe"
		}
		mcpBinary = filepath.Join(filepath.Dir(self), name)
	}
	result, err := install.WriteClientConfig(*clientName, mcpBinary)
	if err != nil {
		fatal(err)
	}
	if os.Getenv("ARENA_API_KEY") == "" {
		fmt.Fprintln(os.Stderr, "提示: 未检测到 ARENA_API_KEY。平台能力（规则束/规格同步/素材生成/AAR 下载/分享）需要先到 https://gf.ccar.fun 登录后在「API Key」页面申请 Key，并设置环境变量 ARENA_API_KEY 后重新运行 install 写入配置。")
	}
	printJSON(result)
}

func parseKVArgs(argv []string) map[string]any {
	args := map[string]any{}
	for _, raw := range argv {
		key, value, found := strings.Cut(raw, "=")
		if !found {
			args["project_root"] = raw
			continue
		}
		if key == "targets" {
			args[key] = splitCSV(value)
			continue
		}
		args[key] = value
	}
	return args
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func stringArg(args map[string]any, key, def string) string {
	if v, ok := args[key].(string); ok && v != "" {
		return v
	}
	return def
}

func printJSON(value any) {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		fatal(err)
	}
	fmt.Println(string(data))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "arena:", err)
	os.Exit(1)
}
