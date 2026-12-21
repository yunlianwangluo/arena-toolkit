// Package mcpserver 实现 arena-toolkit 的 MCP stdio 服务（schema v1）：
// JSON-RPC 2.0 over stdio，方法 initialize/ping/tools/list/tools/call。
// 仅用标准库实现协议子集（长任务走 job 句柄，不依赖客户端进度通知能力）。
package mcpserver

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
)

// supportedProtocolVersions 客户端协商版本白名单；未命中回落默认版。
var supportedProtocolVersions = []string{"2024-11-05", "2025-03-26", "2025-06-18", "2026-07-28"}

const defaultProtocolVersion = "2025-06-18"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Run 处理 stdio 上的 JSON-RPC 请求直到 EOF。
func (s *Server) Run(r io.Reader, w io.Writer) error {
	reader := bufio.NewReader(r)
	writer := bufio.NewWriter(w)
	for {
		line, err := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if line != "" {
			resp := s.handleLine(line)
			if resp != nil {
				data, mErr := json.Marshal(resp)
				if mErr != nil {
					return fmt.Errorf("marshal rpc response: %w", mErr)
				}
				if _, err := writer.Write(append(data, '\n')); err != nil {
					return err
				}
				if err := writer.Flush(); err != nil {
					return err
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (s *Server) handleLine(line string) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal([]byte(line), &req); err != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: nil, Error: &rpcError{Code: -32700, Message: "parse error"}}
	}
	isNotification := len(req.ID) == 0
	switch req.Method {
	case "initialize":
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: s.initializeResult(req.Params)}
	case "ping":
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": toolDefinitions()}}
	case "tools/call":
		result, rpcErr := s.callTool(req.Params)
		if rpcErr != nil {
			return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: rpcErr}
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
	default:
		if isNotification {
			return nil
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "method not found: " + req.Method}}
	}
}

func (s *Server) initializeResult(params json.RawMessage) map[string]any {
	version := defaultProtocolVersion
	var parsed struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &parsed) == nil && parsed.ProtocolVersion != "" {
		for _, supported := range supportedProtocolVersions {
			if parsed.ProtocolVersion == supported {
				version = supported
				break
			}
		}
	}
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "arena-toolkit", "version": "0.1.0"},
		"instructions":    branchRoutingInstructions,
	}
}

// callTool 分发 tools/call；工具业务错误以 isError 结果返回（MCP 约定），
// 协议层错误（未知工具、参数畸形）走 JSON-RPC error。
func (s *Server) callTool(params json.RawMessage) (any, *rpcError) {
	var call struct {
		Name      string         `json:"name"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, &rpcError{Code: -32602, Message: "invalid params"}
	}
	handler, ok := s.tools[call.Name]
	if !ok {
		return nil, &rpcError{Code: -32602, Message: "unknown tool: " + call.Name}
	}
	if call.Arguments == nil {
		call.Arguments = map[string]any{}
	}
	result, err := handler(call.Arguments)
	if err != nil {
		return toolErrorResult(err), nil
	}
	return toolOKResult(result), nil
}

func toolOKResult(result any) map[string]any {
	data, _ := json.Marshal(result)
	out := map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(data)}},
		"isError": false,
	}
	var structured map[string]any
	if json.Unmarshal(data, &structured) == nil {
		out["structuredContent"] = structured
	}
	return out
}

func toolErrorResult(err error) map[string]any {
	body := map[string]any{"error": apierr.Wrap(err, apierr.CodeUnavailable, err.Error())}
	data, _ := json.Marshal(body)
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(data)}},
		"isError": true,
	}
}
