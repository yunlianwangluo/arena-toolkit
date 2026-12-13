// arena-mcp: MCP stdio 服务入口（唯一 Agent 接入形态，见 schema v1）。
// stdout 只承载 JSON-RPC，日志一律走 stderr。
package main

import (
	"fmt"
	"os"

	"github.com/gamearena/arena-toolkit/internal/mcpserver"
)

func main() {
	server, err := mcpserver.NewServer(os.Getenv("ARENA_PROJECT_ROOT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "arena-mcp init failed:", err)
		os.Exit(1)
	}
	if err := server.Run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "arena-mcp stopped:", err)
		os.Exit(1)
	}
}
