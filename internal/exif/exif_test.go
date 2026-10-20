package exif

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func buildTestJPEGWithEXIF(t *testing.T) []byte {
	t.Helper()

	// Encode a tiny 16x12 JPEG first.
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	img.Set(0, 0, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	var rawJPEG bytes.Buffer
	if err := jpeg.Encode(&rawJPEG, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	jpegBytes := rawJPEG.Bytes()

	// Build a minimal Little-Endian TIFF block with IFD0 + ExifSubIFD.
	var tiff bytes.Buffer
	tiff.WriteString("II")
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(0x002A))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(8)) // IFD0 offset

	// IFD0: 4 entries (Make, Model, Orientation, ExifIFDPointer)
	// IFD0 starts at offset 8: 2 + 4*12 + 4 = 54 bytes -> ends at 62
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(4))
	makeStr := "Canon\x00"
	modelStr := "EOS R5\x00"
	makeOff := uint32(62)
	modelOff := makeOff + uint32(len(makeStr))
	subIFDOff := modelOff + uint32(len(modelStr))

	writeEntry := func(tag, typ uint16, count, val uint32) {
		_ = binary.Write(&tiff, binary.LittleEndian, tag)
		_ = binary.Write(&tiff, binary.LittleEndian, typ)
		_ = binary.Write(&tiff, binary.LittleEndian, count)
		_ = binary.Write(&tiff, binary.LittleEndian, val)
	}

	writeEntry(tagMake, 2, uint32(len(makeStr)), makeOff)
	writeEntry(tagModel, 2, uint32(len(modelStr)), modelOff)
	writeEntry(tagOrientation, 3, 1, 6)
	writeEntry(tagExifIFDPointer, 4, 1, subIFDOff)
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(0)) // next IFD

	tiff.WriteString(makeStr)
	tiff.WriteString(modelStr)

	// ExifSubIFD at subIFDOff: 3 entries (ExposureTime, FNumber, ISO)
	// 2 + 3*12 + 4 = 42 bytes
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(3))
	expOff := subIFDOff + 42
	fnumOff := expOff + 8
	writeEntry(tagExposureTime, 5, 1, expOff)
	writeEntry(tagFNumber, 5, 1, fnumOff)
	writeEntry(tagISOSpeedRatings, 3, 1, 400)
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(0))

	// ExposureTime 1/250
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(1))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(250))
	// FNumber 28/10 -> f/2.8
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(28))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(10))

	// Wrap TIFF in APP1 segment right after SOI (0xFF 0xD8).
	var app1 bytes.Buffer
	app1PayloadLen := 2 + 6 + tiff.Len()
	app1.Write([]byte{0xFF, 0xE1})
	_ = binary.Write(&app1, binary.BigEndian, uint16(app1PayloadLen))
	app1.WriteString("Exif\x00\x00")
	app1.Write(tiff.Bytes())

	var out bytes.Buffer
	out.Write(jpegBytes[:2])
	out.Write(app1.Bytes())
	out.Write(jpegBytes[2:])
	return out.Bytes()
}

func TestExtractJPEGEXIF(t *testing.T) {
	data := buildTestJPEGWithEXIF(t)
	meta, err := Extract(data)
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if meta.Format != "jpeg" || meta.Width != 16 || meta.Height != 12 {
		t.Fatalf("unexpected dimensions/format: %+v", meta)
	}
	if !meta.HasEXIF {
		t.Fatalf("expected HasEXIF=true")
	}
	if meta.Make != "Canon" || meta.Model != "EOS R5" {
		t.Fatalf("unexpected camera: make=%q model=%q", meta.Make, meta.Model)
	}
	if meta.Orientation != 6 {
		t.Fatalf("expected orientation 6, got %d", meta.Orientation)
	}
	if meta.ExposureTime != "1/250" {
		t.Fatalf("expected exposure 1/250, got %q", meta.ExposureTime)
	}
	if meta.FNumber != "f/2.8" {
		t.Fatalf("expected f/2.8, got %q", meta.FNumber)
	}
	if meta.ISO != 400 {
		t.Fatalf("expected ISO 400, got %d", meta.ISO)
	}
}

func TestExtractPNGWithoutEXIF(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 10, 20))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	meta, err := Extract(buf.Bytes())
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	if meta.Format != "png" || meta.Width != 10 || meta.Height != 20 || meta.HasEXIF {
		t.Fatalf("unexpected png metadata: %+v", meta)
	}
}

func TestExtractInvalidData(t *testing.T) {
	if _, err := Extract([]byte("not-an-image")); err == nil {
		t.Fatal("expected error for invalid image data")
	}
}
