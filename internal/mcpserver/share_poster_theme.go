package mcpserver

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/assetsync"
	"github.com/gamearena/arena-toolkit/internal/client"
	"github.com/gamearena/arena-toolkit/internal/poster"
)

// themeImageExts 可作为游戏主题图上传的图片扩展名。
var themeImageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true}

// maxThemeImageBytes 限制主题图输入大小，避免误扫进超大渲染图拖慢上传与生成。
const maxThemeImageBytes = 25 << 20

// themeCandidates 汇总本地 assets/、.game-arena/hardware/ 图片素材与云端资源表信息，供挑选主题图。
func (s *Server) themeCandidates(root string, syncSvc *assetsync.Service, resEnv assetsync.ResourcesEnvelope) []poster.ThemeCandidate {
	byRole := map[string]map[string]any{}
	for _, item := range resEnv.Items {
		role, _ := item["role"].(string)
		if role != "" {
			byRole[role] = item
		}
	}
	candidates := make([]poster.ThemeCandidate, 0, len(byRole))
	for _, manifest := range syncSvc.LoadManifest() {
		full, ok := safeProjectAsset(root, manifest.Path)
		if !ok || !themeImageExts[strings.ToLower(filepath.Ext(full))] {
			continue
		}
		info, err := os.Stat(full)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			continue
		}
		resource := byRole[manifest.Role]
		candidates = append(candidates, poster.ThemeCandidate{
			Role:        manifest.Role,
			Name:        stringField(resource, "name"),
			Description: stringField(resource, "description"),
			AssetID:     firstNonEmpty(manifest.AssetID, stringField(resource, "asset_id")),
			LocalPath:   full,
		})
	}
	// 无 manifest 时兜底扫描 assets/，保证未走过 assets_pull 的工程也能生成海报。
	if len(candidates) == 0 {
		walkErr := filepath.WalkDir(filepath.Join(root, "assets"), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					fmt.Fprintf(os.Stderr, "share poster: scan assets failed (path=%s): %v\n", p, err)
				}
				return nil
			}
			if d.IsDir() || !themeImageExts[strings.ToLower(filepath.Ext(p))] {
				return nil
			}
			info, statErr := d.Info()
			if statErr != nil || info.Size() <= 0 {
				return nil
			}
			role := filepath.Base(filepath.Dir(p))
			resource := byRole[role]
			candidates = append(candidates, poster.ThemeCandidate{
				Role:        role,
				Name:        firstNonEmpty(stringField(resource, "name"), filepath.Base(p)),
				Description: stringField(resource, "description"),
				AssetID:     stringField(resource, "asset_id"),
				LocalPath:   p,
			})
			return nil
		})
		if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "share poster: scan assets failed: %v\n", walkErr)
		}
	}
	// 本地缺失但云端仍有 asset_id 的图片资源也可作为主题图兜底。
	for role, item := range byRole {
		if assetType, _ := item["asset_type"].(string); assetType != "" && assetType != "image" {
			continue
		}
		if status, _ := item["status"].(string); status == "SKIPPED" || status == "FAILED" {
			continue
		}
		assetID, _ := item["asset_id"].(string)
		if assetID == "" {
			continue
		}
		found := false
		for _, existing := range candidates {
			if existing.Role == role {
				found = true
				break
			}
		}
		if found {
			continue
		}
		candidates = append(candidates, poster.ThemeCandidate{
			Role:        role,
			Name:        stringField(item, "name"),
			Description: stringField(item, "description"),
			AssetID:     assetID,
		})
	}
	// 机台硬件项目没有游戏资源表，兜底扫描 .game-arena/hardware/ 下的概念/效果参考图。
	candidates = append(candidates, hardwareImageCandidates(root)...)
	return candidates
}

// hardwareImageCandidates 收集硬件设计工程的概念图/效果图/参考图，供模型分享海报挑选主题图。
func hardwareImageCandidates(root string) []poster.ThemeCandidate {
	base := filepath.Join(root, ".game-arena", "hardware")
	info, err := os.Stat(base)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "share poster: stat hardware dir failed (path=%s): %v\n", base, err)
		}
		return nil
	}
	if !info.IsDir() {
		return nil
	}
	candidates := make([]poster.ThemeCandidate, 0, 4)
	walkErr := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				fmt.Fprintf(os.Stderr, "share poster: scan hardware images failed (path=%s): %v\n", p, err)
			}
			return nil
		}
		if d.IsDir() || !themeImageExts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		stat, statErr := d.Info()
		if statErr != nil {
			fmt.Fprintf(os.Stderr, "share poster: stat hardware image failed (path=%s): %v\n", p, statErr)
			return nil
		}
		if stat.Size() <= 0 || stat.Size() > maxThemeImageBytes {
			return nil
		}
		rel, relErr := filepath.Rel(base, p)
		if relErr != nil {
			fmt.Fprintf(os.Stderr, "share poster: resolve hardware image path failed (path=%s): %v\n", p, relErr)
			return nil
		}
		candidates = append(candidates, poster.ThemeCandidate{
			Role:        hardwareImageRole(filepath.ToSlash(rel)),
			Name:        filepath.Base(p),
			Description: "机台硬件设计参考图",
			LocalPath:   p,
		})
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "share poster: scan hardware images failed (path=%s): %v\n", base, walkErr)
	}
	return candidates
}

// hardwareImageRole 按硬件目录/文件名归类素材角色，供主题图打分优先选概念/效果图。
func hardwareImageRole(rel string) string {
	lower := strings.ToLower(rel)
	switch {
	case strings.Contains(lower, "concept") || strings.Contains(lower, "概念"):
		return "concept_render"
	case strings.Contains(lower, "effect") || strings.Contains(lower, "效果"):
		return "effect_render"
	case strings.Contains(lower, "review") || strings.Contains(lower, "compare"):
		return "review_image"
	case strings.Contains(lower, "ref"):
		return "ref_render"
	default:
		return "hardware_render"
	}
}

func safeProjectAsset(root, rel string) (string, bool) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.Contains(rel, "\\") {
		return "", false
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	assetsDir := filepath.Join(root, "assets")
	full := filepath.Join(root, clean)
	if full != assetsDir && !strings.HasPrefix(full, assetsDir+string(filepath.Separator)) {
		return "", false
	}
	return full, true
}

func stringField(item map[string]any, key string) string {
	if item == nil {
		return ""
	}
	value, _ := item[key].(string)
	return strings.TrimSpace(value)
}

// gatewayHost 从网关地址提取平台域名用于海报展示；解析失败时回落到默认接入域名。
func gatewayHost(baseURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err == nil && parsed.Host != "" {
		return parsed.Host
	}
	if fallback, fallbackErr := url.Parse(client.DefaultGatewayURL); fallbackErr == nil && fallback.Host != "" {
		return fallback.Host
	}
	return strings.TrimPrefix(strings.TrimPrefix(client.DefaultGatewayURL, "https://"), "http://")
}

// errPosterWarning 构造分享结果里的海报失败告警文案，不阻断分享链接返回。
func errPosterWarning(err error) string {
	if err == nil {
		return ""
	}
	message := strings.TrimSpace(err.Error())
	if len([]rune(message)) > 200 {
		message = string([]rune(message)[:200]) + "…"
	}
	return message
}
