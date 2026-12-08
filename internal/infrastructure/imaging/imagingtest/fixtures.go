// Package imagingtest generates synthetic image fixtures for tests: solid
// colors, gradients, transparency, aspect ratios, EXIF orientation, and
// deliberately malformed inputs (truncated, trailing data, polyglot,
// oversize headers, animation, decompression bombs). Everything is
// generated in memory; no personal pictures are used.
package imagingtest

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
)

// Solid returns a w x h image filled with c.
func Solid(w, h int, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return m
}

// Gradient returns a horizontal gray ramp from 0 to 255.
func Gradient(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(x * 255 / max(1, w-1))
			m.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	return m
}

// Quadrants returns an image whose four quadrants are red (top-left), green
// (top-right), blue (bottom-left) and white (bottom-right): orientation and
// crop tests can tell where every corner went.
func Quadrants(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{A: 255}
			switch {
			case x < w/2 && y < h/2:
				c.R = 255
			case y < h/2:
				c.G = 255
			case x < w/2:
				c.B = 255
			default:
				c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// PNG encodes m as PNG.
func PNG(m image.Image) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// JPEG encodes m as baseline JPEG (quality 95).
func JPEG(m image.Image) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// WithExifOrientation inserts an APP1 Exif segment with orientation o right
// after the SOI of a JPEG.
func WithExifOrientation(j []byte, o uint16) []byte {
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, byte(o >> 8), byte(o), 0, 0, 0, 0, 0, 0}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	seg = append(seg, payload...)
	out := append([]byte{}, j[:2]...)
	out = append(out, seg...)
	return append(out, j[2:]...)
}

// WithJPEGSegment inserts an APPn/COM segment (marker m) after SOI.
func WithJPEGSegment(j []byte, m byte, payload []byte) []byte {
	seg := []byte{0xff, m, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	seg = append(seg, payload...)
	out := append([]byte{}, j[:2]...)
	out = append(out, seg...)
	return append(out, j[2:]...)
}

// Chunk builds a PNG chunk with a correct CRC.
func Chunk(typ string, body []byte) []byte {
	c := make([]byte, 8, 12+len(body))
	binary.BigEndian.PutUint32(c, uint32(len(body)))
	copy(c[4:], typ)
	c = append(c, body...)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], crc32.ChecksumIEEE(c[4:]))
	return append(c, crc[:]...)
}

// InsertPNGChunk inserts a chunk right after IHDR.
func InsertPNGChunk(p []byte, chunk []byte) []byte {
	at := 8 + 12 + 13
	out := append([]byte{}, p[:at]...)
	out = append(out, chunk...)
	return append(out, p[at:]...)
}

// PNGWithHeader returns a PNG whose IHDR declares w x h but whose IDAT is a
// tiny (invalid for that size) stream: header-based limits must reject it
// before any decode allocates.
func PNGWithHeader(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 6
	out := []byte("\x89PNG\r\n\x1a\n")
	out = append(out, Chunk("IHDR", ihdr)...)
	out = append(out, Chunk("IDAT", []byte{0x78, 0x9c, 0x03, 0x00, 0x00, 0x00, 0x00, 0x01})...)
	return append(out, Chunk("IEND", nil)...)
}

// Bomb returns a small PNG of a large all-black image (high compression
// ratio): within header limits it must still decode under the child's
// memory bound; beyond them it must be rejected before decoding.
func Bomb(w, h int) []byte {
	m := image.NewGray(image.Rect(0, 0, w, h))
	var b bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&b, m); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// APNG marks a PNG as animated with n frames (acTL after IHDR).
func APNG(p []byte, n uint32) []byte {
	body := make([]byte, 8)
	binary.BigEndian.PutUint32(body, n)
	return InsertPNGChunk(p, Chunk("acTL", body))
}

// ZipTail is a minimal local-file-header-like tail used for appended
// archive polyglots (not a working archive).
var ZipTail = []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00polyglot-tail")

// EICAR returns the harmless industry-standard antivirus test string. It
// is assembled at run time so that no source file contains it literally.
func EICAR() []byte {
	parts := []string{`X5O!P%@AP[4\PZX54(P^)7CC)7}`, `$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`}
	return []byte(strings.Join(parts, ""))
}

// Truncate returns the first n bytes of b (or b when shorter).
func Truncate(b []byte, n int) []byte { return append([]byte{}, b[:min(n, len(b))]...) }

// Cat concatenates byte slices.
func Cat(bs ...[]byte) []byte {
	var out []byte
	for _, b := range bs {
		out = append(out, b...)
	}
	return out
}
