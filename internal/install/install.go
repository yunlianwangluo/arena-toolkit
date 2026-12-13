// Package install 把 arena-mcp 注册进各 MCP 客户端的配置（写前备份、冲突不盲盖）。
package install

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Clients 支持自动写配置的客户端名。
var Clients = []string{"claude-code", "codex", "cursor", "trae"}

// Result 安装结果。
type Result struct {
	Client     string `json:"client"`
	ConfigPath string `json:"config_path"`
	BackupPath string `json:"backup_path,omitempty"`
	Updated    bool   `json:"updated"`
}

// WriteClientConfig 按客户端写 MCP 配置。env 只写入网关地址与 API Key 环境名引用
// （Key 明文由用户环境变量 ARENA_API_KEY 提供，配置里只写变量名本身不写值时
// 客户端不支持插值——这里写当前环境值，备份文件同等敏感，提示用户）。
func WriteClientConfig(clientName, mcpBinary string) (Result, error) {
	switch clientName {
	case "claude-code":
		return writeJSONConfig(clientName, ".mcp.json", mcpBinary)
	case "cursor":
		return writeJSONConfig(clientName, filepath.Join(".cursor", "mcp.json"), mcpBinary)
	case "trae":
		return writeJSONConfig(clientName, filepath.Join(".trae", "mcp.json"), mcpBinary)
	case "codex":
		return writeCodexConfig(mcpBinary)
	default:
		return Result{}, fmt.Errorf("unsupported client %q (supported: %s)", clientName, strings.Join(Clients, ", "))
	}
}

// 写入的客户端配置含 API Key 明文，文件与备份一律 0600（本机其他用户不可读）。
func writeJSONConfig(clientName, relPath, mcpBinary string) (Result, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return Result{}, err
	}
	path := filepath.Join(cwd, relPath)
	root := map[string]any{}
	backup := ""
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &root); err != nil {
			return Result{}, fmt.Errorf("parse existing %s: %w", relPath, err)
		}
		backup = path + ".arenabak"
		if err := os.WriteFile(backup, data, 0o600); err != nil {
			return Result{}, fmt.Errorf("backup config: %w", err)
		}
	}
	servers, _ := root["mcpServers"].(map[string]any)
	if servers == nil {
		servers = map[string]any{}
	}
	servers["arena-toolkit"] = map[string]any{
		"command": mcpBinary,
		"env":     envBlock(),
	}
	root["mcpServers"] = servers
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Result{}, err
	}
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return Result{}, err
	}
	return Result{Client: clientName, ConfigPath: path, BackupPath: backup, Updated: true}, nil
}

func writeCodexConfig(mcpBinary string) (Result, error) {
	configPath := os.Getenv("ARENA_CODEX_CONFIG")
	if configPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return Result{}, err
		}
		configPath = filepath.Join(home, ".codex", "config.toml")
	}
	backup := ""
	existing := ""
	if data, err := os.ReadFile(configPath); err == nil {
		existing = string(data)
		if strings.Contains(existing, "[mcp_servers.arena-toolkit]") {
			return Result{Client: "codex", ConfigPath: configPath, Updated: false}, fmt.Errorf("codex config already contains arena-toolkit; edit it manually")
		}
		backup = configPath + ".arenabak"
		if err := os.WriteFile(backup, data, 0o600); err != nil {
			return Result{}, fmt.Errorf("backup config: %w", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return Result{}, err
	}
	var b strings.Builder
	b.WriteString(existing)
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		b.WriteString("\n")
	}
	b.WriteString("\n[mcp_servers.arena-toolkit]\n")
	b.WriteString(fmt.Sprintf("command = %q\n", mcpBinary))
	b.WriteString("\n[mcp_servers.arena-toolkit.env]\n")
	for key, value := range envBlock() {
		b.WriteString(fmt.Sprintf("%s = %q\n", key, value))
	}
	if err := os.WriteFile(configPath, []byte(b.String()), 0o600); err != nil {
		return Result{}, err
	}
	return Result{Client: "codex", ConfigPath: configPath, BackupPath: backup, Updated: true}, nil
}

func envBlock() map[string]string {
	env := map[string]string{}
	if v := os.Getenv("ARENA_GATEWAY_URL"); v != "" {
		env["ARENA_GATEWAY_URL"] = v
	}
	if v := os.Getenv("ARENA_API_KEY"); v != "" {
		env["ARENA_API_KEY"] = v
	}
	return env
}
