package scaffold

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/gamearena/arena-toolkit/internal/apierr"
	"github.com/gamearena/arena-toolkit/internal/canonical"
	"github.com/gamearena/arena-toolkit/templates"
)

// UpdateResult arena update 结果（按受管清单逐文件处置）。
type UpdateResult struct {
	Updated   []string `json:"updated"`
	Unchanged []string `json:"unchanged"`
	// Conflicts 用户已改动而跳过的文件（不覆盖手改）。
	Conflicts []string `json:"conflicts"`
	// Missing 清单有登记但文件已被删除（不复活）。
	Missing []string `json:"missing"`
}

// updateCandidates 可更新的平台文件（模板名为嵌入 FS 中的文件名，scripts/ 下同名）。
var updateCandidates = []string{
	"AGENTS.md",
	"SKILL.md",
	"export_presets.cfg",
	"scripts/serial_bridge.gd",
	"scripts/virtual_mcu.gd",
	"scripts/cloud_tunnel.gd",
	"scripts/cutscene/cutscene_player.gd",
}

// Update 按 platform-manifest.json 受管清单刷新平台文件（arena update）：
// 清单内文件当前哈希与登记一致（用户未改动）才以本二进制嵌入模板覆盖；
// 已改动记冲突跳过（不覆盖手改），已删记缺失跳过（不复活），清单外文件不动。
func Update(root string) (UpdateResult, error) {
	manifestPath := filepath.Join(root, ".game-arena", "platform-manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return UpdateResult{}, apierr.Wrap(err, apierr.CodeNotFound, "platform-manifest.json not found (run arena init first)")
	}
	var manifest platformManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return UpdateResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "platform-manifest.json corrupted")
	}
	registered := map[string]string{}
	for _, f := range manifest.Files {
		registered[f.Path] = f.SHA256
	}
	res := UpdateResult{
		Updated:   []string{},
		Unchanged: []string{},
		Conflicts: []string{},
		Missing:   []string{},
	}
	var changed []string
	for _, rel := range updateCandidates {
		oldHash, tracked := registered[rel]
		if !tracked {
			continue
		}
		full := filepath.Join(root, filepath.FromSlash(rel))
		curHash, err := canonical.HashFile(full)
		if err != nil {
			res.Missing = append(res.Missing, rel)
			continue
		}
		if curHash != oldHash {
			res.Conflicts = append(res.Conflicts, rel)
			continue
		}
		content, err := fs.ReadFile(templates.FS, filepath.Base(rel))
		if err != nil {
			return UpdateResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "read embedded template failed")
		}
		if canonical.HashFileBytes(content) == oldHash {
			res.Unchanged = append(res.Unchanged, rel)
			continue
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			return UpdateResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "write updated file "+rel+" failed")
		}
		res.Updated = append(res.Updated, rel)
		changed = append(changed, rel)
	}
	if len(changed) > 0 {
		if err := RegisterManaged(root, changed); err != nil {
			return UpdateResult{}, apierr.Wrap(err, apierr.CodeUnavailable, "register updated files failed")
		}
	}
	return res, nil
}
