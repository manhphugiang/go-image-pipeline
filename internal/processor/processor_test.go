package processor

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func makeGradientImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x * 255) / maxInt(1, w-1)),
				G: uint8((y * 255) / maxInt(1, h-1)),
				B: 120,
				A: 255,
			})
		}
	}
	return img
}

func TestResizeFitPreservesAspectRatio(t *testing.T) {
	src := makeGradientImage(800, 400)
	thumb := ResizeFit(src, 200, 200)
	if thumb.Bounds().Dx() != 200 || thumb.Bounds().Dy() != 100 {
		t.Fatalf("expected 200x100, got %dx%d", thumb.Bounds().Dx(), thumb.Bounds().Dy())
	}

	// Small image should not be upscaled.
	small := makeGradientImage(64, 32)
	smallThumb := ResizeFit(small, 320, 320)
	if smallThumb.Bounds().Dx() != 64 || smallThumb.Bounds().Dy() != 32 {
		t.Fatalf("expected 64x32 without upscaling, got %dx%d", smallThumb.Bounds().Dx(), smallThumb.Bounds().Dy())
	}
}

func TestWatermarkModifiesBottomRight(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 240, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 240; x++ {
			src.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	wm := Watermark(src, "TEST")
	// Bottom-right area should be darkened by the watermark badge.
	c := wm.RGBAAt(225, 108)
	if c.R >= 250 && c.G >= 250 && c.B >= 250 {
		t.Fatalf("expected watermark badge to modify bottom-right pixel, got %+v", c)
	}
	// Top-left pixel should remain unchanged.
	tl := wm.RGBAAt(0, 0)
	if tl.R != 255 || tl.G != 255 || tl.B != 255 {
		t.Fatalf("expected top-left pixel unchanged, got %+v", tl)
	}
}

func TestProcessBytesPNG(t *testing.T) {
	src := makeGradientImage(400, 200)
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatalf("encode png: %v", err)
	}

	res, err := ProcessBytes(buf.Bytes(), Options{
		ThumbWidth:  100,
		ThumbHeight: 100,
		Watermark:   "ARGO-TEST",
	})
	if err != nil {
		t.Fatalf("ProcessBytes failed: %v", err)
	}
	if res.Format != "png" {
		t.Fatalf("expected png format, got %s", res.Format)
	}
	if res.ThumbWidth != 100 || res.ThumbHeight != 50 {
		t.Fatalf("unexpected thumb dims: %dx%d", res.ThumbWidth, res.ThumbHeight)
	}
	if len(res.ThumbnailBytes) == 0 || len(res.WatermarkedBytes) == 0 {
		t.Fatal("expected non-empty output bytes")
	}
}
