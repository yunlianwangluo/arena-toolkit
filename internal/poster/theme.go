package poster

import (
	"fmt"
	"strings"
)

// ThemeCandidate 可作为海报生成输入图候选的游戏美术素材。
// LocalPath 优先（每次从本地文件重新上传换新 asset_id，规避云端素材过期）；
// AssetID 仅在本地文件缺失时兜底。
type ThemeCandidate struct {
	Role        string
	Name        string
	Description string
	AssetID     string
	LocalPath   string
}

// SelectTheme 从候选素材中挑选最能代表游戏主题的整屏图（场景背景 > 封面/主题 > logo）。
func SelectTheme(candidates []ThemeCandidate) (ThemeCandidate, bool) {
	best := ThemeCandidate{}
	bestScore := -1 << 30
	found := false
	for _, candidate := range candidates {
		if candidate.LocalPath == "" && candidate.AssetID == "" {
			continue
		}
		score := themeScore(candidate)
		if !found || score > bestScore {
			best = candidate
			bestScore = score
			found = true
		}
	}
	return best, found
}

func themeScore(c ThemeCandidate) int {
	role := strings.ToLower(strings.TrimSpace(c.Role))
	text := strings.ToLower(c.Role + " " + c.Name + " " + c.Description)
	score := 0
	if c.LocalPath != "" {
		score += 20
	}
	if c.AssetID != "" {
		score += 10
	}
	switch role {
	case "scene_bg", "scene", "background", "bg", "key_visual", "cover":
		score += 100
	case "concept_render", "effect_render", "device_render", "hardware_render":
		score += 95
	case "game_logo", "logo":
		score += 60
	}
	if strings.Contains(text, "主题") || strings.Contains(text, "封面") || strings.Contains(text, "主视觉") ||
		strings.Contains(text, "key visual") || strings.Contains(text, "poster") || strings.Contains(text, "cover") ||
		strings.Contains(text, "效果图") || strings.Contains(text, "概念图") || strings.Contains(text, "渲染图") ||
		strings.Contains(text, "concept") || strings.Contains(text, "render") {
		score += 70
	}
	if strings.Contains(role, "scene") || strings.Contains(role, "background") {
		score += 50
	}
	if strings.Contains(role, "logo") {
		score += 40
	}
	if strings.Contains(role, "character") || strings.Contains(role, "hero") || strings.Contains(role, "player") {
		score += 30
	}
	if strings.Contains(role, "intro_frame") {
		score += 25
	}
	if strings.Contains(role, "sprite") || strings.Contains(role, "sheet") || strings.Contains(role, "animation") ||
		strings.Contains(role, "frames") || strings.Contains(role, "turnaround") {
		score -= 70
	}
	if strings.Contains(role, "hazard") || strings.Contains(role, "ui") || strings.Contains(role, "ground_texture") ||
		strings.Contains(role, "sfx") || strings.Contains(role, "bgm") || strings.Contains(role, "audio") {
		score -= 55
	}
	if strings.Contains(role, "tile") || strings.Contains(role, "note") || strings.Contains(role, "lane") ||
		strings.Contains(role, "target") {
		score -= 35
	}
	if strings.Contains(role, "review") || strings.Contains(role, "compare") || strings.Contains(role, "screenshot") {
		score -= 45
	}
	return score
}

func slotText(spec map[string]any, key string) string {
	if spec == nil {
		return ""
	}
	if value, ok := spec[key]; ok && value != nil {
		return strings.TrimSpace(fmt.Sprint(value))
	}
	parts := strings.Split(key, ".")
	var current any = spec
	for _, part := range parts {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current, ok = object[part]
		if !ok || current == nil {
			return ""
		}
	}
	return strings.TrimSpace(fmt.Sprint(current))
}

func clampRunes(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if limit <= 0 || len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit])
}

// BuildPosterPrompt 构造 image_to_image 提示词：沿用主题图风格，强调视觉冲击力，
// 并在顶部与底部分别预留游戏 Logo、二维码/平台信息区。
func BuildPosterPrompt(spec map[string]any, theme ThemeCandidate) string {
	subject := "游戏推广海报"
	titleLabel := "游戏名"
	goalLabel := "玩法"
	styleLabel := "美术风格"
	if branch := strings.ToLower(slotText(spec, "branch")); strings.Contains(branch, "hardware") {
		subject = "街机机台/硬件设计推广海报"
		titleLabel = "项目名"
		goalLabel = "设计目标"
		styleLabel = "外观风格"
	}
	parts := []string{
		"请以这张主题图为基础，创作一张竖版 9:16 手机全屏比例（720:1280 竖屏构图）的" + subject + "。",
		"延续原图的美术风格、主体造型、场景与配色，但必须具有强烈的视觉冲击力，让看到海报的人眼前一亮：宏大震撼的透视与构图、戏剧性的主光束与体积光、鲜明的冷暖色彩对比、高速冲刺的动感与火花/尘埃/能量粒子特效、清晰突出的视觉焦点主体、电影级光影质感与丰富细节；拒绝平淡灰暗、构图松散、主体过小的画面。",
		"主体与视觉焦点居中，左右两侧留给可裁切的环境延伸。",
	}
	if title := slotText(spec, "title"); title != "" {
		parts = append(parts, titleLabel+"："+clampRunes(title, 40))
	}
	if goal := slotText(spec, "goal"); goal != "" {
		parts = append(parts, goalLabel+"："+clampRunes(goal, 120))
	}
	if style := slotText(spec, "presentation.art_style"); style != "" {
		parts = append(parts, styleLabel+"："+clampRunes(style, 40))
	}
	if description := strings.TrimSpace(theme.Description); description != "" {
		parts = append(parts, "主题元素："+clampRunes(description, 60))
	}
	parts = append(parts,
		"画面上方约 22% 与下方约 26% 区域保持简洁干净（深色柔和渐变、暗部虚化或纯色留白），不要放主体、文字与二维码，分别用于后期叠加游戏 Logo 与二维码/平台信息。",
		"整张海报不要出现任何文字、数字、水印或二维码。",
	)
	return clampRunes(strings.Join(parts, ""), 1024)
}
