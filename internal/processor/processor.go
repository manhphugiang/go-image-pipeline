package processor

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
)

// Options configures thumbnail sizing, watermarking, and output encoding.
type Options struct {
	ThumbWidth  int
	ThumbHeight int
	Watermark   string
	JPEGQuality int
}

// DefaultOptions returns sensible defaults for thumbnail and watermark processing.
func DefaultOptions() Options {
	return Options{
		ThumbWidth:  320,
		ThumbHeight: 320,
		Watermark:   "go-image-pipeline",
		JPEGQuality: 85,
	}
}

// Result holds the encoded thumbnail and watermarked image bytes along with dimensions.
type Result struct {
	Format           string
	OrigWidth        int
	OrigHeight       int
	ThumbWidth       int
	ThumbHeight      int
	ThumbnailBytes   []byte
	WatermarkedBytes []byte
}

// ProcessBytes decodes raw image bytes and produces a resized thumbnail and a watermarked copy.
func ProcessBytes(data []byte, opts Options) (*Result, error) {
	if opts.ThumbWidth <= 0 {
		opts.ThumbWidth = 320
	}
	if opts.ThumbHeight <= 0 {
		opts.ThumbHeight = 320
	}
	if opts.JPEGQuality <= 0 || opts.JPEGQuality > 100 {
		opts.JPEGQuality = 85
	}

	src, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}

	origBounds := src.Bounds()
	thumb := ResizeFit(src, opts.ThumbWidth, opts.ThumbHeight)

	wmText := strings.TrimSpace(opts.Watermark)
	var watermarked image.Image
	if wmText != "" {
		watermarked = Watermark(src, wmText)
	} else {
		watermarked = toRGBA(src)
	}

	outFmt := normalizeOutputFormat(format)
	thumbBytes, err := EncodeImage(thumb, outFmt, opts.JPEGQuality)
	if err != nil {
		return nil, fmt.Errorf("encode thumbnail: %w", err)
	}
	wmBytes, err := EncodeImage(watermarked, outFmt, opts.JPEGQuality)
	if err != nil {
		return nil, fmt.Errorf("encode watermarked: %w", err)
	}

	return &Result{
		Format:           outFmt,
		OrigWidth:        origBounds.Dx(),
		OrigHeight:       origBounds.Dy(),
		ThumbWidth:       thumb.Bounds().Dx(),
		ThumbHeight:      thumb.Bounds().Dy(),
		ThumbnailBytes:   thumbBytes,
		WatermarkedBytes: wmBytes,
	}, nil
}

// ResizeFit scales src to fit within maxWidth x maxHeight while preserving aspect ratio.
func ResizeFit(src image.Image, maxWidth, maxHeight int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}

	scaleW := float64(maxWidth) / float64(sw)
	scaleH := float64(maxHeight) / float64(sh)
	scale := math.Min(scaleW, scaleH)
	if scale > 1.0 {
		// Do not upscale small images beyond their original size.
		scale = 1.0
	}

	dw := int(math.Max(1, math.Round(float64(sw)*scale)))
	dh := int(math.Max(1, math.Round(float64(sh)*scale)))

	rgbaSrc := toRGBA(src)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))

	if dw == sw && dh == sh {
		draw.Draw(dst, dst.Bounds(), rgbaSrc, image.Point{}, draw.Src)
		return dst
	}

	xRatio := float64(sw-1) / math.Max(1, float64(dw-1))
	yRatio := float64(sh-1) / math.Max(1, float64(dh-1))

	for y := 0; y < dh; y++ {
		sy := float64(y) * yRatio
		y0 := int(math.Floor(sy))
		y1 := minInt(y0+1, sh-1)
		fy := sy - float64(y0)

		for x := 0; x < dw; x++ {
			sx := float64(x) * xRatio
			x0 := int(math.Floor(sx))
			x1 := minInt(x0+1, sw-1)
			fx := sx - float64(x0)

			c00 := rgbaSrc.RGBAAt(x0, y0)
			c10 := rgbaSrc.RGBAAt(x1, y0)
			c01 := rgbaSrc.RGBAAt(x0, y1)
			c11 := rgbaSrc.RGBAAt(x1, y1)

			r := bilerp(c00.R, c10.R, c01.R, c11.R, fx, fy)
			g := bilerp(c00.G, c10.G, c01.G, c11.G, fx, fy)
			b := bilerp(c00.B, c10.B, c01.B, c11.B, fx, fy)
			a := bilerp(c00.A, c10.A, c01.A, c11.A, fx, fy)

			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}

// Watermark draws a semi-transparent badge with text in the bottom-right corner of src.
func Watermark(src image.Image, text string) *image.RGBA {
	dst := toRGBA(src)
	text = strings.TrimSpace(text)
	if text == "" {
		return dst
	}

	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := 1
	if w >= 600 && h >= 400 {
		scale = 2
	}

	glyphW := 5 * scale
	glyphH := 7 * scale
	spacing := 1 * scale
	padX := 8 * scale
	padY := 5 * scale

	textW := len(text)*(glyphW+spacing) - spacing
	boxW := textW + padX*2
	boxH := glyphH + padY*2

	margin := 8 * scale
	x0 := maxInt(0, w-boxW-margin)
	y0 := maxInt(0, h-boxH-margin)
	x1 := minInt(w, x0+boxW)
	y1 := minInt(h, y0+boxH)

	// Draw semi-transparent dark backdrop.
	badgeRect := image.Rect(x0, y0, x1, y1)
	draw.Draw(dst, badgeRect, &image.Uniform{C: color.NRGBA{R: 15, G: 23, B: 42, A: 165}}, image.Point{}, draw.Over)

	// Render bitmap glyphs in crisp off-white.
	fg := color.RGBA{R: 248, G: 250, B: 252, A: 240}
	curX := x0 + padX
	curY := y0 + padY
	for i := 0; i < len(text); i++ {
		if curX+glyphW > w {
			break
		}
		drawGlyph(dst, curX, curY, scale, text[i], fg)
		curX += glyphW + spacing
	}

	return dst
}

// EncodeImage encodes img as "jpeg" or "png".
func EncodeImage(img image.Image, format string, jpegQuality int) ([]byte, error) {
	var buf bytes.Buffer
	switch format {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			return nil, err
		}
	default:
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

func normalizeOutputFormat(in string) string {
	if strings.EqualFold(in, "png") {
		return "png"
	}
	return "jpeg"
}

func toRGBA(src image.Image) *image.RGBA {
	sb := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, sb.Dx(), sb.Dy()))
	draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)
	return dst
}

func bilerp(c00, c10, c01, c11 uint8, fx, fy float64) uint8 {
	top := float64(c00)*(1-fx) + float64(c10)*fx
	bot := float64(c01)*(1-fx) + float64(c11)*fx
	val := top*(1-fy) + bot*fy
	if val < 0 {
		return 0
	}
	if val > 255 {
		return 255
	}
	return uint8(math.Round(val))
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func drawGlyph(dst *image.RGBA, x0, y0, scale int, ch byte, c color.RGBA) {
	rows := glyph5x7(ch)
	for row := 0; row < 7; row++ {
		bits := rows[row]
		for col := 0; col < 5; col++ {
			if (bits & (1 << (4 - col))) != 0 {
				for sy := 0; sy < scale; sy++ {
					for sx := 0; sx < scale; sx++ {
						px := x0 + col*scale + sx
						py := y0 + row*scale + sy
						if image.Pt(px, py).In(dst.Bounds()) {
							dst.SetRGBA(px, py, c)
						}
					}
				}
			}
		}
	}
}

// glyph5x7 returns a compact 5x7 bitmap for uppercase/lowercase ASCII & common punctuation.
func glyph5x7(ch byte) [7]uint8 {
	if ch >= 'a' && ch <= 'z' {
		ch = ch - 'a' + 'A'
	}
	if g, ok := font5x7[ch]; ok {
		return g
	}
	return [7]uint8{0, 0, 0, 0, 0, 0, 0}
}

var font5x7 = map[byte][7]uint8{
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x1E},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'I': {0x0E, 0x04, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'J': {0x07, 0x02, 0x02, 0x02, 0x02, 0x12, 0x0C},
	'K': {0x11, 0x12, 0x14, 0x18, 0x14, 0x12, 0x11},
	'L': {0x10, 0x10, 0x10, 0x10, 0x10, 0x10, 0x1F},
	'M': {0x11, 0x1B, 0x15, 0x15, 0x11, 0x11, 0x11},
	'N': {0x11, 0x19, 0x15, 0x13, 0x11, 0x11, 0x11},
	'O': {0x0E, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'Q': {0x0E, 0x11, 0x11, 0x11, 0x15, 0x12, 0x0D},
	'R': {0x1E, 0x11, 0x11, 0x1E, 0x14, 0x12, 0x11},
	'S': {0x0F, 0x10, 0x10, 0x0E, 0x01, 0x01, 0x1E},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'U': {0x11, 0x11, 0x11, 0x11, 0x11, 0x11, 0x0E},
	'V': {0x11, 0x11, 0x11, 0x11, 0x11, 0x0A, 0x04},
	'W': {0x11, 0x11, 0x11, 0x15, 0x15, 0x1B, 0x11},
	'X': {0x11, 0x11, 0x0A, 0x04, 0x0A, 0x11, 0x11},
	'Y': {0x11, 0x11, 0x0A, 0x04, 0x04, 0x04, 0x04},
	'Z': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x10, 0x1F},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x02, 0x04, 0x08, 0x1F},
	'3': {0x1F, 0x02, 0x04, 0x02, 0x01, 0x11, 0x0E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	'_': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1F},
	'.': {0x00, 0x00, 0x00, 0x00, 0x00, 0x0C, 0x0C},
	':': {0x00, 0x0C, 0x0C, 0x00, 0x0C, 0x0C, 0x00},
	'/': {0x01, 0x02, 0x02, 0x04, 0x08, 0x08, 0x10},
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
}
