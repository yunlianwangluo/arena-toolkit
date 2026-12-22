// Package poster 在 Agent 侧把游戏主题图生成的推广底图合成可分享海报：
// 写入二维码（试玩链接）与街机工坊平台信息，成品由调用方上传 OSS。
package poster

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"strings"

	"github.com/skip2/go-qrcode"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	// Width/Height 成品海报固定 9:16 竖版手机全屏尺寸（与竖屏街机 720x1280 同比例），便于手机端保存与转发。
	Width  = 1080
	Height = 1920
	// bandTop 底部平台信息区起点，对应生成提示词预留的干净留白区域。
	bandTop = 1360
	// logoTop/logoHeight/logoMarginX 顶部游戏 Logo 叠加区：居中、限高，避免压住中部画面主体。
	logoTop     = 58
	logoHeight  = 360
	logoMarginX = 120
)

// Options 海报合成参数。BaseImage 为 image_to_image 生成的底图；LogoImage 为可选游戏 Logo（透明底 PNG）；
// ShareURL 编码进二维码。
type Options struct {
	BaseImage []byte
	LogoImage []byte
	ShareURL  string
	Host      string
}

// Compose 将底图铺满 3:4 画布，并叠加底部街机工坊信息与试玩二维码。
func Compose(opts Options) ([]byte, error) {
	if strings.TrimSpace(opts.ShareURL) == "" {
		return nil, fmt.Errorf("share url is required")
	}
	base, _, err := image.Decode(bytes.NewReader(opts.BaseImage))
	if err != nil {
		return nil, fmt.Errorf("decode poster base image: %w", err)
	}
	canvas := image.NewNRGBA(image.Rect(0, 0, Width, Height))
	drawCover(canvas, base)
	drawTopPanel(canvas)
	if err := drawGameLogo(canvas, opts.LogoImage); err != nil {
		return nil, err
	}
	drawBottomPanel(canvas)
	if err := drawBrandInfo(canvas, opts.Host); err != nil {
		return nil, err
	}
	if err := drawQRCard(canvas, opts.ShareURL); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, fmt.Errorf("encode poster png: %w", err)
	}
	return out.Bytes(), nil
}

// drawCover 等比缩放底图并居中裁切，铺满整张海报。
func drawCover(dst *image.NRGBA, src image.Image) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	scale := math.Max(float64(Width)/float64(sw), float64(Height)/float64(sh))
	dw := int(math.Ceil(float64(sw) * scale))
	dh := int(math.Ceil(float64(sh) * scale))
	scaled := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, b, xdraw.Src, nil)
	offsetX := (dw - Width) / 2
	offsetY := (dh - Height) / 2
	srcRect := image.Rect(offsetX, offsetY, offsetX+Width, offsetY+Height)
	xdraw.Draw(dst, dst.Bounds(), scaled, srcRect.Min, xdraw.Src)
}

// drawTopPanel 在顶部预留区叠加暗色渐变，让浅色游戏 Logo 在任何底图上都清晰醒目。
func drawTopPanel(dst *image.NRGBA) {
	end := 480
	for y := 0; y < end; y += 1 {
		progress := float64(y) / float64(end)
		alpha := 0.50 * (1.0 - progress)
		blendRow(dst, y, color.NRGBA{R: 6, G: 8, B: 20, A: uint8(math.Round(alpha * 255))})
	}
}

// drawGameLogo 把游戏 Logo 去透明留白后等比缩放、水平居中叠加到顶部预留区；未提供则跳过。
func drawGameLogo(dst *image.NRGBA, logoBytes []byte) error {
	if len(logoBytes) == 0 {
		return nil
	}
	logo, _, err := image.Decode(bytes.NewReader(logoBytes))
	if err != nil {
		return fmt.Errorf("decode game logo: %w", err)
	}
	box := opaqueBounds(logo)
	if box.Empty() {
		return nil
	}
	width := int(math.Round(float64(box.Dx()) * float64(logoHeight) / float64(box.Dy())))
	height := logoHeight
	if width > Width-2*logoMarginX {
		width = Width - 2*logoMarginX
		height = int(math.Round(float64(box.Dy()) * float64(width) / float64(box.Dx())))
	}
	scaled := image.NewNRGBA(image.Rect(0, 0, width, height))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), logo, box, xdraw.Src, nil)
	drawImageAt(dst, scaled, (Width-width)/2, logoTop)
	return nil
}

// opaqueBounds 计算 Logo 非透明像素包围盒，去掉透明底留白，保证视觉居中且尺寸贴合预留区。
func opaqueBounds(src image.Image) image.Rectangle {
	b := src.Bounds()
	minX, minY, maxX, maxY := b.Max.X, b.Max.Y, b.Min.X, b.Min.Y
	found := false
	for y := b.Min.Y; y < b.Max.Y; y += 1 {
		for x := b.Min.X; x < b.Max.X; x += 1 {
			_, _, _, a := src.At(x, y).RGBA()
			if a <= 0x8000 {
				continue
			}
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x+1 > maxX {
				maxX = x + 1
			}
			if y+1 > maxY {
				maxY = y + 1
			}
			found = true
		}
	}
	if !found {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}

// drawBottomPanel 在预留留白区叠加暗色渐变，保证金字与二维码稳定可读。
func drawBottomPanel(dst *image.NRGBA) {
	start := bandTop
	end := Height
	for y := start; y < end; y += 1 {
		progress := float64(y-start) / float64(end-start)
		alpha := 0.0
		switch {
		case progress < 0.35:
			alpha = 0.55 * (progress / 0.35)
		default:
			alpha = 0.55 + 0.35*((progress-0.35)/0.65)
		}
		rowColor := color.NRGBA{R: 6, G: 8, B: 20, A: uint8(math.Round(alpha * 255))}
		blendRow(dst, y, rowColor)
	}
}

func blendRow(dst *image.NRGBA, y int, c color.NRGBA) {
	if y < 0 || y >= dst.Bounds().Dy() {
		return
	}
	for x := 0; x < dst.Bounds().Dx(); x += 1 {
		blendPixel(dst, x, y, c)
	}
}

// blendPixel 标准 source-over 混合，用于圆角卡片与文字抗锯齿边缘。
func blendPixel(dst *image.NRGBA, x, y int, src color.NRGBA) {
	if !(image.Point{X: x, Y: y}.In(dst.Bounds())) || src.A == 0 {
		return
	}
	sa := float64(src.A) / 255
	bg := dst.NRGBAAt(x, y)
	ba := float64(bg.A) / 255
	outA := sa + ba*(1-sa)
	if outA <= 0 {
		dst.SetNRGBA(x, y, color.NRGBA{})
		return
	}
	blend := func(sc, bc uint8) uint8 {
		return uint8(math.Round((float64(sc)*sa + float64(bc)*ba*(1-sa)) / outA))
	}
	dst.SetNRGBA(x, y, color.NRGBA{
		R: blend(src.R, bg.R),
		G: blend(src.G, bg.G),
		B: blend(src.B, bg.B),
		A: uint8(math.Round(outA * 255)),
	})
}

func drawRoundedRect(dst *image.NRGBA, x, y, w, h, radius int, c color.NRGBA) {
	for py := y; py < y+h; py += 1 {
		for px := x; px < x+w; px += 1 {
			dx := 0.0
			if px < x+radius {
				dx = float64(x + radius - px)
			} else if px >= x+w-radius {
				dx = float64(px - (x + w - radius - 1))
			}
			dy := 0.0
			if py < y+radius {
				dy = float64(y + radius - py)
			} else if py >= y+h-radius {
				dy = float64(py - (y + h - radius - 1))
			}
			if dx == 0 && dy == 0 {
				blendPixel(dst, px, py, c)
				continue
			}
			dist := math.Hypot(dx, dy)
			coverage := float64(radius) - dist + 0.5
			if coverage <= 0 {
				continue
			}
			if coverage > 1 {
				coverage = 1
			}
			pixelColor := c
			pixelColor.A = uint8(math.Round(float64(c.A) * coverage))
			blendPixel(dst, px, py, pixelColor)
		}
	}
}

func drawImageAt(dst *image.NRGBA, src image.Image, x, y int) {
	width := src.Bounds().Dx()
	height := src.Bounds().Dy()
	target := image.Rect(x, y, x+width, y+height)
	xdraw.Over.Draw(dst, target, src, src.Bounds().Min)
}

func scaleToHeight(src image.Image, targetHeight int) *image.NRGBA {
	b := src.Bounds()
	if b.Dy() <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 0, 0))
	}
	scale := float64(targetHeight) / float64(b.Dy())
	w := int(math.Round(float64(b.Dx()) * scale))
	h := targetHeight
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(out, out.Bounds(), src, b, xdraw.Src, nil)
	return out
}

func drawBrandInfo(dst *image.NRGBA, host string) error {
	icon, err := decodeEmbedded(brandIconPNG)
	if err != nil {
		return err
	}
	iconScaled := scaleToHeight(icon, 122)
	drawImageAt(dst, iconScaled, 64, 1558)

	name, err := decodeEmbedded(brandNamePNG)
	if err != nil {
		return err
	}
	drawImageAt(dst, scaleToHeight(name, 78), 214, 1546)

	english, err := decodeEmbedded(brandEnPNG)
	if err != nil {
		return err
	}
	drawImageAt(dst, scaleToHeight(english, 32), 214, 1638)

	tagline, err := decodeEmbedded(brandTaglinePNG)
	if err != nil {
		return err
	}
	drawImageAt(dst, scaleToHeight(tagline, 36), 212, 1692)

	hostText := strings.TrimSpace(host)
	if hostText != "" {
		if err := drawLatinText(dst, hostText, 214, 1752, 32, color.NRGBA{R: 207, G: 188, B: 255, A: 240}); err != nil {
			return err
		}
	}
	return nil
}

func drawLatinText(dst *image.NRGBA, text string, x, y int, size float64, c color.NRGBA) error {
	parsed, err := opentype.Parse(gobold.TTF)
	if err != nil {
		return fmt.Errorf("parse embedded latin font: %w", err)
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return fmt.Errorf("create latin font face: %w", err)
	}
	defer face.Close()
	drawer := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.P(x, y+int(size)),
	}
	drawer.DrawString(text)
	return nil
}

func drawQRCard(dst *image.NRGBA, shareURL string) error {
	const (
		cardX    = 708
		cardY    = 1538
		cardSize = 308
		padding  = 12
	)
	accentColor := color.NRGBA{R: 126, G: 47, B: 240, A: 230}
	drawRoundedRect(dst, cardX, cardY, cardSize, cardSize, 26, accentColor)
	drawRoundedRect(dst, cardX+3, cardY+3, cardSize-6, cardSize-6, 23, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

	qrPNG, err := qrcode.Encode(shareURL, qrcode.Medium, 512)
	if err != nil {
		return fmt.Errorf("encode poster qr code: %w", err)
	}
	qrImg, err := png.Decode(bytes.NewReader(qrPNG))
	if err != nil {
		return fmt.Errorf("decode poster qr code: %w", err)
	}
	size := cardSize - padding*2
	qrScaled := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.NearestNeighbor.Scale(qrScaled, qrScaled.Bounds(), qrImg, qrImg.Bounds(), xdraw.Src, nil)
	drawImageAt(dst, qrScaled, cardX+padding, cardY+padding)

	caption, err := decodeEmbedded(scanPlayPNG)
	if err != nil {
		return err
	}
	captionScaled := scaleToHeight(caption, 44)
	drawImageAt(dst, captionScaled, cardX+(cardSize-captionScaled.Bounds().Dx())/2, cardY+cardSize+16)
	return nil
}

func decodeEmbedded(data []byte) (image.Image, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode embedded poster asset: %w", err)
	}
	return img, nil
}
