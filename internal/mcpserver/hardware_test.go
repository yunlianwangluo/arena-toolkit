package mcpserver

import (
	"testing"
	"time"
)

func TestBuildHardwareManifest(t *testing.T) {
	spec := map[string]any{
		"hardware": map[string]any{
			"profile":          "android_mcu",
			"protocol_version": "v1",
			"protocol_doc_ref": "doc-1",
			"serial":           map[string]any{"port": "ttyUSB0", "baud_rate": float64(9600)},
			"peripherals": []any{
				map[string]any{"type": "coin", "kind": "inherent", "enabled": false},
				map[string]any{"type": "lamp", "kind": "adjustable", "enabled": false},
				map[string]any{"type": "ticket", "kind": "optional", "enabled": false},
				map[string]any{"type": "card", "kind": "optional", "enabled": true},
			},
			"calibration": map[string]any{"coin_threshold": float64(100)},
		},
	}
	rules := map[string]any{
		"serial_defaults":       map[string]any{"port": "ttyS1", "baud_rate": float64(57600), "data_bits": float64(8), "stop_bits": float64(1), "parity": "even"},
		"integration_checklist": []any{"项一", "项二"},
	}
	m := buildHardwareManifest(spec, rules, time.Unix(0, 0).UTC())
	if m["hardware_profile"] != "android_mcu" || m["protocol_version"] != "v1" || m["protocol_doc_ref"] != "doc-1" {
		t.Fatalf("identity fields wrong: %v", m)
	}
	serial, _ := m["serial"].(map[string]any)
	// port/baud 取规格书，其余取规则束默认。
	if serial["port"] != "ttyUSB0" || serial["baud_rate"] != 9600 || serial["data_bits"] != 8 || serial["parity"] != "even" {
		t.Fatalf("serial merge wrong: %v", serial)
	}
	peripherals, _ := m["peripherals"].([]any)
	if len(peripherals) != 3 {
		t.Fatalf("expected 3 frozen peripherals (optional-disabled dropped), got %v", peripherals)
	}
	for _, p := range peripherals {
		pm, _ := p.(map[string]any)
		if pm["enabled"] != true {
			t.Fatalf("frozen peripheral not forced enabled: %v", pm)
		}
	}
	if m["calibration"] == nil {
		t.Fatal("calibration missing")
	}
	checklist, _ := m["integration_checklist"].([]string)
	if len(checklist) != 2 || checklist[0] != "项一" {
		t.Fatalf("checklist from rules wrong: %v", checklist)
	}
}

func TestBuildHardwareManifestDefaults(t *testing.T) {
	m := buildHardwareManifest(nil, nil, time.Unix(0, 0).UTC())
	serial, _ := m["serial"].(map[string]any)
	if serial["port"] != "ttyS0" || serial["baud_rate"] != 115200 || serial["data_bits"] != 8 || serial["stop_bits"] != 1 || serial["parity"] != "none" {
		t.Fatalf("default serial wrong: %v", serial)
	}
	if p, _ := m["peripherals"].([]any); len(p) != 0 {
		t.Fatalf("peripherals should be empty: %v", m["peripherals"])
	}
	if _, present := m["calibration"]; present {
		t.Fatalf("calibration should be omitted when absent: %v", m)
	}
	if cl, _ := m["integration_checklist"].([]string); len(cl) != 8 {
		t.Fatalf("default checklist wrong: %v", cl)
	}
}
