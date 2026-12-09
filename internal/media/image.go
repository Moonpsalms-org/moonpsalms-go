package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
)

const MaxImageBytes = 15 << 20

var ErrInvalidImage = errors.New("invalid or oversized image")
var ErrUnavailable = errors.New("media storage is not configured")

func imageInfo(body []byte) (string, string, int32, int32, error) {
	if len(body) == 0 || len(body) > MaxImageBytes {
		return "", "", 0, 0, ErrInvalidImage
	}
	w, h := 0, 0
	format := ""
	if len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP" {
		var err error
		w, h, err = webpDimensions(body)
		if err != nil {
			return "", "", 0, 0, err
		}
		format = "webp"
	} else {
		cfg, f, err := image.DecodeConfig(bytes.NewReader(body))
		if err != nil {
			return "", "", 0, 0, ErrInvalidImage
		}
		w, h, format = cfg.Width, cfg.Height, f
	}
	if w <= 0 || h <= 0 || w > 10000 || h > 10000 || int64(w)*int64(h) > 40_000_000 {
		return "", "", 0, 0, ErrInvalidImage
	}
	if format != "webp" {
		if _, f, err := image.Decode(bytes.NewReader(body)); err != nil || f != format {
			return "", "", 0, 0, ErrInvalidImage
		}
	}
	switch format {
	case "jpeg":
		return "image/jpeg", "jpg", int32(w), int32(h), nil
	case "png", "gif", "webp":
		return "image/" + format, format, int32(w), int32(h), nil
	}
	return "", "", 0, 0, ErrInvalidImage
}

func webpDimensions(b []byte) (w, h int, err error) {
	if len(b) < 20 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" || uint64(binary.LittleEndian.Uint32(b[4:8]))+8 != uint64(len(b)) {
		return 0, 0, ErrInvalidImage
	}
	u24 := func(p []byte) int { return int(p[0]) | int(p[1])<<8 | int(p[2])<<16 }
	canvas, frame := false, false
	for offset := 12; offset < len(b); {
		if len(b)-offset < 8 {
			return 0, 0, ErrInvalidImage
		}
		n := int(binary.LittleEndian.Uint32(b[offset+4 : offset+8]))
		end := offset + 8 + n
		if end < offset || end+n%2 > len(b) {
			return 0, 0, ErrInvalidImage
		}
		p := b[offset+8 : end]
		var width, height int
		switch string(b[offset : offset+4]) {
		case "VP8 ":
			if frame || len(p) < 10 || p[0]&1 != 0 || !bytes.Equal(p[3:6], []byte{0x9d, 1, 0x2a}) {
				return 0, 0, ErrInvalidImage
			}
			frame = true
			width = int(binary.LittleEndian.Uint16(p[6:8]) & 0x3fff)
			height = int(binary.LittleEndian.Uint16(p[8:10]) & 0x3fff)
		case "VP8L":
			if frame || len(p) < 5 || p[0] != 0x2f || p[4]&0xe0 != 0 {
				return 0, 0, ErrInvalidImage
			}
			frame = true
			bits := binary.LittleEndian.Uint32(p[1:5])
			width, height = 1+int(bits&0x3fff), 1+int(bits>>14&0x3fff)
		case "VP8X":
			if canvas || frame || len(p) != 10 || p[0]&0xc1 != 0 || p[1] != 0 || p[2] != 0 || p[3] != 0 {
				return 0, 0, ErrInvalidImage
			}
			canvas = true
			width, height = 1+u24(p[4:7]), 1+u24(p[7:10])
		default:
			offset = end + n%2
			continue
		}
		if width <= 0 || height <= 0 || (w != 0 && (w != width || h != height)) {
			return 0, 0, ErrInvalidImage
		}
		w, h = width, height
		offset = end + n%2
	}
	if w == 0 || h == 0 {
		return 0, 0, ErrInvalidImage
	}
	return w, h, nil
}
