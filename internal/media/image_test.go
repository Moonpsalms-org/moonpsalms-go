package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func pngImage(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func webpImage(kind string, w, h int) []byte {
	var p []byte
	switch kind {
	case "VP8 ":
		p = make([]byte, 10)
		copy(p[3:], []byte{0x9d, 1, 0x2a})
		binary.LittleEndian.PutUint16(p[6:], uint16(w))
		binary.LittleEndian.PutUint16(p[8:], uint16(h))
	case "VP8L":
		p = make([]byte, 5)
		p[0] = 0x2f
		binary.LittleEndian.PutUint32(p[1:], uint32(w-1)|uint32(h-1)<<14)
	case "VP8X":
		p = make([]byte, 10)
		for i := range 3 {
			p[4+i] = byte((w - 1) >> (8 * i))
			p[7+i] = byte((h - 1) >> (8 * i))
		}
	}
	b := make([]byte, 20+len(p)+len(p)%2)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WEBP")
	copy(b[12:], kind)
	binary.LittleEndian.PutUint32(b[16:], uint32(len(p)))
	copy(b[20:], p)
	return b
}

func TestImageFormatsAndLimits(t *testing.T) {
	mismatch := append(webpImage("VP8X", 2, 3), webpImage("VP8L", 7000, 6000)[12:]...)
	binary.LittleEndian.PutUint32(mismatch[4:], uint32(len(mismatch)-8))
	extended := append(webpImage("VP8X", 2, 3), webpImage("VP8L", 2, 3)[12:]...)
	binary.LittleEndian.PutUint32(extended[4:], uint32(len(extended)-8))

	// Ancillary odd-length chunk followed by valid VP8 frame exercises default skip + padding.
	ancillary := make([]byte, 0, 64)
	ancillary = append(ancillary, "RIFF"...)
	ancillary = append(ancillary, 0, 0, 0, 0)
	ancillary = append(ancillary, "WEBP"...)
	ancillary = append(ancillary, "EXIF"...)
	ancillary = binary.LittleEndian.AppendUint32(ancillary, 3)
	ancillary = append(ancillary, 'a', 'b', 'c', 0)
	ancillary = append(ancillary, webpImage("VP8 ", 2, 3)[12:]...)
	binary.LittleEndian.PutUint32(ancillary[4:], uint32(len(ancillary)-8))

	// WebP containing only an ancillary chunk and no image frame.
	noFrameWebP := make([]byte, 0, 24)
	noFrameWebP = append(noFrameWebP, "RIFF"...)
	noFrameWebP = binary.LittleEndian.AppendUint32(noFrameWebP, 16)
	noFrameWebP = append(noFrameWebP, "WEBPEXIF"...)
	noFrameWebP = binary.LittleEndian.AppendUint32(noFrameWebP, 4)
	noFrameWebP = append(noFrameWebP, 1, 2, 3, 4)

	// WebP with chunk length claiming more bytes than remain in container.
	badChunkLen := append([]byte(nil), webpImage("VP8 ", 2, 3)...)
	binary.LittleEndian.PutUint32(badChunkLen[16:], 999)

	// WebP with duplicate VP8 frame chunks.
	dupFrame := append(webpImage("VP8 ", 2, 3), webpImage("VP8 ", 2, 3)[12:]...)
	binary.LittleEndian.PutUint32(dupFrame[4:], uint32(len(dupFrame)-8))

	// WebP with trailing partial chunk header (<8 bytes).
	trailingShort := append(webpImage("VP8 ", 2, 3), 'X', 'Y', 'Z', 'W')
	binary.LittleEndian.PutUint32(trailingShort[4:], uint32(len(trailingShort)-8))

	// Bad VP8 magic, bad VP8L signature, bad VP8X reserved bits.
	badVP8 := append([]byte(nil), webpImage("VP8 ", 2, 3)...)
	badVP8[23] = 0x00
	badVP8L := append([]byte(nil), webpImage("VP8L", 2, 3)...)
	badVP8L[20] = 0x00
	badVP8X := append([]byte(nil), webpImage("VP8X", 2, 3)...)
	badVP8X[20] = 0x80

	// Truncated PNG (valid IHDR for DecodeConfig, corrupt body for Decode).
	validPNG := pngImage(t)
	truncatedPNG := append([]byte(nil), validPNG[:len(validPNG)-8]...)

	var jpg, gifBytes bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	if err := jpeg.Encode(&jpg, img, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&gifBytes, img, nil); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name      string
		body      []byte
		mime, ext string
		invalid   bool
	}{
		{"PNG", validPNG, "image/png", "png", false},
		{"JPEG", jpg.Bytes(), "image/jpeg", "jpg", false},
		{"GIF", gifBytes.Bytes(), "image/gif", "gif", false},
		{"VP8", webpImage("VP8 ", 2, 3), "image/webp", "webp", false},
		{"VP8L", webpImage("VP8L", 2, 3), "image/webp", "webp", false},
		{"VP8X", webpImage("VP8X", 2, 3), "image/webp", "webp", false},
		{"consistent extended frame", extended, "image/webp", "webp", false},
		{"webp with ancillary chunk", ancillary, "image/webp", "webp", false},
		{"empty body", nil, "", "", true},
		{"large width", webpImage("VP8X", 10001, 1), "", "", true},
		{"pixel bomb", webpImage("VP8X", 7000, 6000), "", "", true},
		{"mismatched extended frame dimensions", mismatch, "", "", true},
		{"webp without frame", noFrameWebP, "", "", true},
		{"webp illegal chunk length", badChunkLen, "", "", true},
		{"webp duplicate frame", dupFrame, "", "", true},
		{"webp trailing partial chunk", trailingShort, "", "", true},
		{"webp invalid VP8 magic", badVP8, "", "", true},
		{"webp invalid VP8L signature", badVP8L, "", "", true},
		{"webp invalid VP8X flags", badVP8X, "", "", true},
		{"truncated webp", webpImage("VP8L", 2, 3)[:22], "", "", true},
		{"truncated png fails full decode", truncatedPNG, "", "", true},
		{"oversized file", make([]byte, MaxImageBytes+1), "", "", true},
		{"not image", []byte("<svg></svg>"), "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mime, ext, w, h, err := imageInfo(tt.body)
			if tt.invalid {
				if !errors.Is(err, ErrInvalidImage) {
					t.Fatalf("image error: got %v, want %v", err, ErrInvalidImage)
				}
				return
			}
			if err != nil || mime != tt.mime || ext != tt.ext || w != 2 || h != 3 {
				t.Fatalf("image: got mime=%q ext=%q size=%dx%d err=%v, want mime=%q ext=%q size=2x3", mime, ext, w, h, err, tt.mime, tt.ext)
			}
		})
	}
}
