// Package canonical 实现与服务端一致的同步内容哈希（schema v1 §1）。
// 服务端同口径实现位于 game-service/internal/domain/canonical.go，两侧
// 均为「解码为 generic JSON → encoding/json 键序排序编码 → SHA256 hex」，
// 跨 module 不直接引用，靠同一算法与测试向量保持一致。
package canonical

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

// HashValue 对已解码 JSON 值计算规范哈希。
func HashValue(value any) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode canonical json: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// StripDeployHardware 返回剔除硬件部署段（hardware.serial/cloud_tunnel）的规格副本。
// 部署真值（端口、波特率、云地址）是设备级配置、不进规格对账哈希：本地改即生效，
// 不触发 spec_push 重新登记；玩法与模块开关等契约面仍在哈希内。
func StripDeployHardware(values map[string]any) map[string]any {
	out := make(map[string]any, len(values))
	for k, v := range values {
		out[k] = v
	}
	if hw, ok := out["hardware"].(map[string]any); ok {
		clone := make(map[string]any, len(hw))
		for k, v := range hw {
			if k == "serial" || k == "cloud_tunnel" {
				continue
			}
			clone[k] = v
		}
		if len(clone) == 0 {
			delete(out, "hardware")
		} else {
			out["hardware"] = clone
		}
	}
	return out
}

// HashSpecJSON 对规格 JSON 计算对账哈希（硬件部署段剔除后）。
func HashSpecJSON(raw []byte) (string, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("decode canonical json: %w", err)
	}
	if m, ok := value.(map[string]any); ok {
		value = StripDeployHardware(m)
	}
	return HashValue(value)
}

// HashJSON 对原始 JSON 字节计算规范哈希（键序不敏感）。
// 解码口径与服务端一致（普通 float64，不用 UseNumber），保证两侧哈希相等。
func HashJSON(raw []byte) (string, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("decode canonical json: %w", err)
	}
	return HashValue(value)
}

// HashFileBytes 计算文件内容 SHA256 hex（素材登记与清单校验用，非 JSON 规范哈希）。
func HashFileBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// HashFile 读取并哈希文件内容。
func HashFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return HashFileBytes(data), nil
}
