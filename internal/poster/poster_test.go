package poster

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestSelectThemePrefersSceneOverLogoAndHazards(t *testing.T) {
	theme, ok := SelectTheme([]ThemeCandidate{
		{Role: "hazard_spike", Name: "尖刺", LocalPath: "assets/hazard_spike/spike.png"},
		{Role: "game_logo", Name: "游戏 Logo", LocalPath: "assets/game_logo/logo.png"},
		{Role: "character_animation", Name: "角色动画", LocalPath: "assets/character_animation/anim.png"},
		{Role: "scene_bg", Name: "主场景", Description: "古墓长廊远景背景", LocalPath: "assets/scene_bg/scene_bg.png"},
	})
	if !ok {
		t.Fatal("expected a theme candidate")
	}
	if theme.Role != "scene_bg" {
		t.Fatalf("selected role = %q, want scene_bg", theme.Role)
	}
}

func TestSelectThemeFallsBackToLogoAndHandlesEmpty(t *testing.T) {
	theme, ok := SelectTheme([]ThemeCandidate{
		{Role: "game_logo", Name: "logo", AssetID: "a1"},
		{Role: "tile", Name: "方块", AssetID: "a2"},
	})
	if !ok || theme.Role != "game_logo" {
		t.Fatalf("fallback theme = %+v ok=%v", theme, ok)
	}
	if _, ok := SelectTheme([]ThemeCandidate{{Role: "scene", Name: "无文件无资产"}}); ok {
		t.Fatal("candidate without local path or asset id should be ignored")
	}
}

func TestBuildPosterPromptIncludesThemeAndReservedArea(t *testing.T) {
	spec := map[string]any{
		"title":                  "遗迹疾跑",
		"goal":                   "在古墓长廊中躲避机关不断奔跑",
		"presentation.art_style": "复古像素",
	}
	prompt := BuildPosterPrompt(spec, ThemeCandidate{Description: "古墓长廊远景背景"})
	for _, want := range []string{"遗迹疾跑", "复古像素", "古墓长廊远景背景", "9:16", "视觉冲击力", "眼前一亮", "上方约 22%", "下方约 26%", "Logo", "二维码"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt missing %q: %s", want, prompt)
		}
	}
	if len([]rune(prompt)) > 1024 {
		t.Fatalf("prompt too long: %d", len([]rune(prompt)))
	}
}

func TestBuildPosterPromptUsesHardwareWording(t *testing.T) {
	spec := map[string]any{
		"branch":                 "arcade_hardware",
		"title":                  "街机机柜",
		"goal":                   "双人街机结构",
		"presentation.art_style": "工业设计",
	}
	prompt := BuildPosterPrompt(spec, ThemeCandidate{Description: "机台概念效果图"})
	for _, want := range []string{
		"街机机台/硬件设计推广海报",
		"项目名：街机机柜",
		"设计目标：双人街机结构",
		"外观风格：工业设计",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("hardware prompt missing %q: %s", want, prompt)
		}
	}
}

func TestComposeProducesPosterWithQr(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 768, 1024))
	for y := 0; y < 1024; y += 1 {
		for x := 0; x < 768; x += 1 {
			base.SetNRGBA(x, y, color.NRGBA{R: 40, G: 90, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, base); err != nil {
		t.Fatal(err)
	}
	out, err := Compose(Options{
		BaseImage: buf.Bytes(),
		ShareURL:  "https://gf.ccar.fun/shares/demo/?expires=1&token=abc",
		Host:      "gf.ccar.fun",
	})
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	poster, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode poster: %v", err)
	}
	if poster.Bounds().Dx() != Width || poster.Bounds().Dy() != Height {
		t.Fatalf("poster size = %dx%d, want %dx%d", poster.Bounds().Dx(), poster.Bounds().Dy(), Width, Height)
	}
	// 二维码卡片为白底，中心附近应存在白色像素（证明二维码与底板已写入）。
	whiteCount := 0
	for y := 1560; y < 1830; y += 4 {
		for x := 720; x < 1000; x += 4 {
			r, g, b, _ := poster.At(x, y).RGBA()
			if r > 60000 && g > 60000 && b > 60000 {
				whiteCount++
			}
		}
	}
	if whiteCount == 0 {
		t.Fatal("poster QR card area has no white pixels")
	}
	// 底部遮罩应比原图更暗，保证平台信息可读。
	r, g, b, _ := poster.At(20, Height-20).RGBA()
	if r>>8 > 80 || g>>8 > 80 || b>>8 > 80 {
		t.Fatalf("bottom band too bright: r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
}

func TestComposeDrawsGameLogoInTopArea(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 768, 1024))
	for y := 0; y < 1024; y += 1 {
		for x := 0; x < 768; x += 1 {
			base.SetNRGBA(x, y, color.NRGBA{R: 30, G: 40, B: 60, A: 255})
		}
	}
	var baseBuf bytes.Buffer
	if err := png.Encode(&baseBuf, base); err != nil {
		t.Fatal(err)
	}
	logo := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	for y := 0; y < 100; y += 1 {
		for x := 0; x < 200; x += 1 {
			if x >= 20 && x < 180 && y >= 10 && y < 90 {
				logo.SetNRGBA(x, y, color.NRGBA{R: 240, G: 190, B: 60, A: 255})
			}
		}
	}
	var logoBuf bytes.Buffer
	if err := png.Encode(&logoBuf, logo); err != nil {
		t.Fatal(err)
	}
	out, err := Compose(Options{BaseImage: baseBuf.Bytes(), LogoImage: logoBuf.Bytes(), ShareURL: "https://gf.ccar.fun/shares/demo/?token=abc"})
	if err != nil {
		t.Fatalf("compose with logo: %v", err)
	}
	poster, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode poster: %v", err)
	}
	r, g, b, _ := poster.At(Width/2, logoTop+logoHeight/2).RGBA()
	if r>>8 < 150 || g>>8 < 100 || b>>8 > 120 {
		t.Fatalf("logo not drawn at top center: r=%d g=%d b=%d", r>>8, g>>8, b>>8)
	}
}

func TestComposeRejectsInvalidLogo(t *testing.T) {
	base := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	var baseBuf bytes.Buffer
	if err := png.Encode(&baseBuf, base); err != nil {
		t.Fatal(err)
	}
	if _, err := Compose(Options{BaseImage: baseBuf.Bytes(), LogoImage: []byte("not an image"), ShareURL: "https://gf.ccar.fun/shares/demo/?token=abc"}); err == nil {
		t.Fatal("expected decode game logo error")
	}
}

func TestComposeRequiresShareURL(t *testing.T) {
	if _, err := Compose(Options{BaseImage: []byte("bad")}); err == nil {
		t.Fatal("expected error for missing share url")
	}
}
