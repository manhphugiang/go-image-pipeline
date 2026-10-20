package exif

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strings"
)

// Metadata holds extracted image dimensions, format, and EXIF/text tags.
type Metadata struct {
	Format           string            `json:"format"`
	Width            int               `json:"width"`
	Height           int               `json:"height"`
	HasEXIF          bool              `json:"has_exif"`
	Make             string            `json:"make,omitempty"`
	Model            string            `json:"model,omitempty"`
	Software         string            `json:"software,omitempty"`
	DateTime         string            `json:"date_time,omitempty"`
	DateTimeOriginal string            `json:"date_time_original,omitempty"`
	Orientation      uint16            `json:"orientation,omitempty"`
	ExposureTime     string            `json:"exposure_time,omitempty"`
	FNumber          string            `json:"f_number,omitempty"`
	ISO              uint16            `json:"iso,omitempty"`
	FocalLength      string            `json:"focal_length,omitempty"`
	TextTags         map[string]string `json:"text_tags,omitempty"`
}

const (
	tagMake             uint16 = 0x010F
	tagModel            uint16 = 0x0110
	tagOrientation      uint16 = 0x0112
	tagSoftware         uint16 = 0x0131
	tagDateTime         uint16 = 0x0132
	tagExifIFDPointer   uint16 = 0x8769
	tagExposureTime     uint16 = 0x829A
	tagFNumber          uint16 = 0x829D
	tagISOSpeedRatings  uint16 = 0x8827
	tagDateTimeOriginal uint16 = 0x9003
	tagFocalLength      uint16 = 0x920A
)

// Extract reads image configuration and any embedded JPEG EXIF or PNG tEXt metadata.
func Extract(data []byte) (Metadata, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Metadata{}, fmt.Errorf("decode image config: %w", err)
	}

	meta := Metadata{
		Format: format,
		Width:  cfg.Width,
		Height: cfg.Height,
	}

	switch format {
	case "jpeg":
		parseJPEGEXIF(data, &meta)
	case "png":
		parsePNGText(data, &meta)
	}

	return meta, nil
}

// ExtractReader reads all bytes from r up to limitBytes (or 64MB if <= 0) and extracts metadata.
func ExtractReader(r io.Reader, limitBytes int64) (Metadata, error) {
	if limitBytes <= 0 {
		limitBytes = 64 << 20
	}
	data, err := io.ReadAll(io.LimitReader(r, limitBytes))
	if err != nil {
		return Metadata{}, fmt.Errorf("read image: %w", err)
	}
	return Extract(data)
}

func parseJPEGEXIF(data []byte, meta *Metadata) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return
	}

	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			break
		}
		// Skip fill bytes
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++

		// SOS (0xDA) or EOI (0xD9) ends header metadata scanning.
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		// Standalone markers without length
		if marker == 0x00 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if pos+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			break
		}
		payload := data[pos+2 : pos+segLen]
		if marker == 0xE1 && len(payload) >= 6 && bytes.Equal(payload[:6], []byte("Exif\x00\x00")) {
			parseTIFF(payload[6:], meta)
			return
		}
		pos += segLen
	}
}

func parseTIFF(tiff []byte, meta *Metadata) {
	if len(tiff) < 8 {
		return
	}

	var order binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		order = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		order = binary.BigEndian
	default:
		return
	}

	if order.Uint16(tiff[2:4]) != 0x002A {
		return
	}
	ifd0Offset := int(order.Uint32(tiff[4:8]))
	if ifd0Offset < 8 || ifd0Offset >= len(tiff) {
		return
	}

	meta.HasEXIF = true
	exifSubIFDOffset := parseIFD(tiff, ifd0Offset, order, meta)
	if exifSubIFDOffset > 0 && exifSubIFDOffset < len(tiff) {
		parseIFD(tiff, exifSubIFDOffset, order, meta)
	}
}

func parseIFD(tiff []byte, offset int, order binary.ByteOrder, meta *Metadata) int {
	if offset+2 > len(tiff) {
		return 0
	}
	count := int(order.Uint16(tiff[offset : offset+2]))
	entriesStart := offset + 2
	if entriesStart+count*12 > len(tiff) {
		return 0
	}

	var exifPtr int
	for i := 0; i < count; i++ {
		entry := tiff[entriesStart+i*12 : entriesStart+(i+1)*12]
		tag := order.Uint16(entry[0:2])
		typ := order.Uint16(entry[2:4])
		valCount := int(order.Uint32(entry[4:8]))
		rawVal := entry[8:12]

		switch tag {
		case tagMake:
			if s, ok := readASCII(tiff, order, typ, valCount, rawVal); ok {
				meta.Make = s
			}
		case tagModel:
			if s, ok := readASCII(tiff, order, typ, valCount, rawVal); ok {
				meta.Model = s
			}
		case tagSoftware:
			if s, ok := readASCII(tiff, order, typ, valCount, rawVal); ok {
				meta.Software = s
			}
		case tagDateTime:
			if s, ok := readASCII(tiff, order, typ, valCount, rawVal); ok {
				meta.DateTime = s
			}
		case tagDateTimeOriginal:
			if s, ok := readASCII(tiff, order, typ, valCount, rawVal); ok {
				meta.DateTimeOriginal = s
			}
		case tagOrientation:
			if v, ok := readShort(order, typ, valCount, rawVal); ok {
				meta.Orientation = v
			}
		case tagISOSpeedRatings:
			if v, ok := readShort(order, typ, valCount, rawVal); ok {
				meta.ISO = v
			}
		case tagExposureTime:
			if num, den, ok := readRational(tiff, order, typ, valCount, rawVal); ok && den > 0 {
				meta.ExposureTime = formatRationalFraction(num, den)
			}
		case tagFNumber:
			if num, den, ok := readRational(tiff, order, typ, valCount, rawVal); ok && den > 0 {
				meta.FNumber = fmt.Sprintf("f/%.1f", float64(num)/float64(den))
			}
		case tagFocalLength:
			if num, den, ok := readRational(tiff, order, typ, valCount, rawVal); ok && den > 0 {
				meta.FocalLength = fmt.Sprintf("%.1fmm", float64(num)/float64(den))
			}
		case tagExifIFDPointer:
			if typ == 4 && valCount == 1 {
				exifPtr = int(order.Uint32(rawVal))
			}
		}
	}
	return exifPtr
}

func readASCII(tiff []byte, order binary.ByteOrder, typ uint16, count int, rawVal []byte) (string, bool) {
	if typ != 2 || count <= 0 {
		return "", false
	}
	var raw []byte
	if count <= 4 {
		raw = rawVal[:count]
	} else {
		off := int(order.Uint32(rawVal))
		if off < 0 || off+count > len(tiff) {
			return "", false
		}
		raw = tiff[off : off+count]
	}
	return strings.TrimRight(string(raw), "\x00 "), true
}

func readShort(order binary.ByteOrder, typ uint16, count int, rawVal []byte) (uint16, bool) {
	if typ != 3 || count < 1 {
		return 0, false
	}
	return order.Uint16(rawVal[0:2]), true
}

func readRational(tiff []byte, order binary.ByteOrder, typ uint16, count int, rawVal []byte) (uint32, uint32, bool) {
	if typ != 5 || count < 1 {
		return 0, 0, false
	}
	off := int(order.Uint32(rawVal))
	if off < 0 || off+8 > len(tiff) {
		return 0, 0, false
	}
	return order.Uint32(tiff[off : off+4]), order.Uint32(tiff[off+4 : off+8]), true
}

func formatRationalFraction(num, den uint32) string {
	if num == 0 {
		return "0"
	}
	if num < den && den%num == 0 {
		return fmt.Sprintf("1/%d", den/num)
	}
	if num >= den && num%den == 0 {
		return fmt.Sprintf("%d", num/den)
	}
	return fmt.Sprintf("%d/%d", num, den)
}

func parsePNGText(data []byte, meta *Metadata) {
	pngSig := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}
	if len(data) < len(pngSig) || !bytes.Equal(data[:8], pngSig) {
		return
	}
	pos := 8
	for pos+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		chunkType := string(data[pos+4 : pos+8])
		dataStart := pos + 8
		dataEnd := dataStart + length
		if length < 0 || dataEnd+4 > len(data) {
			break
		}
		if chunkType == "tEXt" {
			payload := data[dataStart:dataEnd]
			if nul := bytes.IndexByte(payload, 0); nul > 0 && nul+1 <= len(payload) {
				if meta.TextTags == nil {
					meta.TextTags = make(map[string]string)
				}
				meta.TextTags[string(payload[:nul])] = string(payload[nul+1:])
			}
		}
		if chunkType == "IEND" {
			break
		}
		pos = dataEnd + 4
	}
}
