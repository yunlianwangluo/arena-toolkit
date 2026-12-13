package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/assetsync"
)

// defaultSerial 协议默认串口参数（规则束缺失时的兜底，与协议文档默认一致）。
var defaultSerial = map[string]any{
	"port": "ttyS0", "baud_rate": 115200, "data_bits": 8, "stop_bits": 1, "parity": "none",
}

// defaultIntegrationChecklist 现场联调清单（规则束缺失时的兜底，与服务端默认一致）。
var defaultIntegrationChecklist = []string{
	"确认端口与波特率",
	"串口握手",
	"外设连接与缺失降级",
	"输入输出校准",
	"投币/计分对账",
	"断线重连",
	"异常恢复",
	"长时间运行稳定性",
}

// freezeHardwareManifest 构建时冻结能力清单到 .game-arena/hardware.json。
// 镜像服务端 CapabilityManifest 形状：只保留最终启用的外设并强制标记启用，
// 串口按「规格书 > 规则束默认 > 协议默认」逐字段合并。回执随后对该文件
// 计算哈希登记，保证产物与冻结输入可追溯。
func (s *Server) freezeHardwareManifest(ctx context.Context, root string, syncSvc *assetsync.Service) error {
	var spec map[string]any
	if env, err := syncSvc.LoadSpec(); err == nil {
		spec = env.Spec
	}
	var rules map[string]any
	if res, err := syncSvc.Rules(ctx, false); err == nil && len(res.Bundle) > 0 {
		_ = json.Unmarshal(res.Bundle, &rules)
	}
	manifest := buildHardwareManifest(spec, rules, time.Now())
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "marshal hardware manifest failed")
	}
	dir := filepath.Join(root, ".game-arena")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "create .game-arena dir failed")
	}
	if err := os.WriteFile(filepath.Join(dir, "hardware.json"), append(data, '\n'), 0o644); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "write hardware.json failed")
	}
	return nil
}

// buildHardwareManifest 由本地 spec 与规则束组装冻结清单（纯函数，便于单测）。
func buildHardwareManifest(spec, rules map[string]any, now time.Time) map[string]any {
	hardware, _ := spec["hardware"].(map[string]any)
	manifest := map[string]any{
		"hardware_profile":      stringValue(hardware["profile"]),
		"protocol_version":      stringValue(hardware["protocol_version"]),
		"protocol_doc_ref":      stringValue(hardware["protocol_doc_ref"]),
		"serial":                resolveSerialForManifest(hardware, rules),
		"peripherals":           freezePeripherals(hardware),
		"integration_checklist": integrationChecklist(rules),
		"generated_at":          now,
	}
	if calibration, ok := hardware["calibration"].(map[string]any); ok && len(calibration) > 0 {
		manifest["calibration"] = calibration
	}
	return manifest
}

// resolveSerialForManifest 逐字段合并串口：规格书 > 规则束默认 > 协议默认。
func resolveSerialForManifest(hardware, rules map[string]any) map[string]any {
	out := make(map[string]any, len(defaultSerial))
	for k, v := range defaultSerial {
		out[k] = v
	}
	overlay := func(from map[string]any) {
		for k := range defaultSerial {
			if v, present := from[k]; present && serialFieldSet(v) {
				out[k] = v
			}
		}
	}
	if defaults, ok := rules["serial_defaults"].(map[string]any); ok {
		overlay(defaults)
	}
	if serial, ok := hardware["serial"].(map[string]any); ok {
		overlay(serial)
	}
	for _, k := range []string{"baud_rate", "data_bits", "stop_bits"} {
		if n, ok := intValue(out[k]); ok {
			out[k] = n
		}
	}
	return out
}

// serialFieldSet 判断串口字段值是否算“已填写”（空串/零值视为未填，镜像服务端 ResolveSerial）。
func serialFieldSet(v any) bool {
	if v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) != ""
	}
	if n, ok := intValue(v); ok {
		return n != 0
	}
	return true
}

// freezePeripherals 只保留最终启用的外设并强制标记启用（镜像服务端 EffectiveEnabled）。
func freezePeripherals(hardware map[string]any) []any {
	frozen := []any{}
	items, _ := hardware["peripherals"].([]any)
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := m["kind"].(string)
		enabled, _ := m["enabled"].(bool)
		if kind != "inherent" && kind != "adjustable" && !enabled {
			continue
		}
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		cp["enabled"] = true
		frozen = append(frozen, cp)
	}
	return frozen
}

func integrationChecklist(rules map[string]any) []string {
	if raw, ok := rules["integration_checklist"].([]any); ok {
		out := []string{}
		for _, v := range raw {
			if s, ok := v.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return append([]string{}, defaultIntegrationChecklist...)
}

func intValue(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	default:
		return 0, false
	}
}
