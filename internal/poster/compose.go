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
	// Width/Height 成品海报固定 3:4 竖版尺寸，便于手机端保存与转发。
	Width  = 1080
	Height = 1440
	// bandTop 底部平台信息区起点，对应生成提示词预留的干净留白区域。
	bandTop = 1120
)

// Options 海报合成参数。BaseImage 为 image_to_image 生成的底图；ShareURL 编码进二维码。
type Options struct {
	BaseImage []byte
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

// drawBottomPanel 在预留留白区叠加暗色渐变，保证金字与二维码稳定可读。
func drawBottomPanel(dst *image.NRGBA) {
	start := 1040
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
	iconScaled := scaleToHeight(icon, 92)
	drawImageAt(dst, iconScaled, 64, 1172)

	name, err := decodeEmbedded(brandNamePNG)
	if err != nil {
		return err
	}
	drawImageAt(dst, scaleToHeight(name, 58), 174, 1164)

	english, err := decodeEmbedded(brandEnPNG)
	if err != nil {
		return err
	}
	drawImageAt(dst, scaleToHeight(english, 24), 178, 1226)

	tagline, err := decodeEmbedded(brandTaglinePNG)
	if err != nil {
		return err
	}
	drawImageAt(dst, scaleToHeight(tagline, 27), 176, 1268)

	hostText := strings.TrimSpace(host)
	if hostText != "" {
		if err := drawLatinText(dst, hostText, 178, 1312, 24, color.NRGBA{R: 207, G: 188, B: 255, A: 240}); err != nil {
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
		cardX    = 784
		cardY    = 1150
		cardSize = 232
		padding  = 9
	)
	accentColor := color.NRGBA{R: 126, G: 47, B: 240, A: 230}
	drawRoundedRect(dst, cardX, cardY, cardSize, cardSize, 22, accentColor)
	drawRoundedRect(dst, cardX+3, cardY+3, cardSize-6, cardSize-6, 19, color.NRGBA{R: 255, G: 255, B: 255, A: 255})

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
	captionScaled := scaleToHeight(caption, 34)
	drawImageAt(dst, captionScaled, cardX+(cardSize-captionScaled.Bounds().Dx())/2, 1392)
	return nil
}

func decodeEmbedded(data []byte) (image.Image, error) {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode embedded poster asset: %w", err)
	}
	return img, nil
}
