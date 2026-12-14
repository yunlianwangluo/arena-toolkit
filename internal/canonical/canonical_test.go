package canonical_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/gamearena/arena-toolkit/internal/canonical"
)

// TestHashKeyOrderInsensitive 验证键序不敏感与服务端同口径：
// {"b":1,"a":2} 与 {"a":2,"b":1} 必须同哈希，且等于 sha256(`{"a":2,"b":1}`)。
func TestHashKeyOrderInsensitive(t *testing.T) {
	h1, err := canonical.HashJSON([]byte(`{"b":1,"a":2}`))
	if err != nil {
		t.Fatal(err)
	}
	h2, err := canonical.HashJSON([]byte(`{"a":2,"b":1}`))
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256([]byte(`{"a":2,"b":1}`))
	if h1 != h2 || h1 != hex.EncodeToString(want[:]) {
		t.Fatalf("hash mismatch: %s %s want %s", h1, h2, hex.EncodeToString(want[:]))
	}
	empty, err := canonical.HashValue([]any{})
	if err != nil {
		t.Fatal(err)
	}
	wantEmpty, _ := canonical.HashJSON([]byte(`[]`))
	if empty != wantEmpty {
		t.Fatalf("empty hash mismatch: %s vs %s", empty, wantEmpty)
	}
}

// TestHashSpecIgnoresDeployFields 验证硬件部署段不进规格对账哈希：
// 只差 serial/cloud_tunnel 部署值的两份规格必须同哈希，玩法字段差异必须异哈希。
func TestHashSpecIgnoresDeployFields(t *testing.T) {
	base := `{"title":"T","hardware":{"serial":{"port":"ttyS0","baud_rate":115200},"cloud_tunnel":{"host":"","port":0}},"scoring":{"relic":100}}`
	deployChanged := `{"title":"T","hardware":{"serial":{"port":"ttyS2","baud_rate":38400},"cloud_tunnel":{"host":"mqttx.example.com","port":1883}},"scoring":{"relic":100}}`
	playChanged := `{"title":"T","hardware":{"serial":{"port":"ttyS2","baud_rate":38400},"cloud_tunnel":{"host":"mqttx.example.com","port":1883}},"scoring":{"relic":200}}`
	hBase, err := canonical.HashSpecJSON([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	hDeploy, err := canonical.HashSpecJSON([]byte(deployChanged))
	if err != nil {
		t.Fatal(err)
	}
	hPlay, err := canonical.HashSpecJSON([]byte(playChanged))
	if err != nil {
		t.Fatal(err)
	}
	if hBase != hDeploy {
		t.Fatalf("deploy-only change must keep hash: base=%s deploy=%s", hBase, hDeploy)
	}
	if hBase == hPlay {
		t.Fatalf("gameplay change must change hash: base=%s play=%s", hBase, hPlay)
	}
}
