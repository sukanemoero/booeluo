package media

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

func encodePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func encodeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDecodeHeader(t *testing.T) {
	pngData := encodePNG(t, 7, 3)
	jpegData := encodeJPEG(t, 5, 9)
	good := []struct {
		name string
		data []byte
		want Info
	}{
		{"png", pngData, Info{PNG, 7, 3}},
		{"png header only", pngData[:33], Info{PNG, 7, 3}},
		{"jpeg", jpegData, Info{JPEG, 5, 9}},
		{"ppm ascii with comments", []byte("P3\n# comment\n4 # inline\n 4\n255\n0 0 0"), Info{PPM, 4, 4}},
		{"ppm binary", append([]byte("P6 2 1 255\n"), 1, 2, 3, 4, 5, 6), Info{PPM, 2, 1}},
		{"ppm comment right after magic", []byte("P6#c\n3 2 255\n"), Info{PPM, 3, 2}},
		{"ppm max dimension", []byte("P6 2147483647 1 255\n"), Info{PPM, MaxDimension, 1}},
		{"ppm 16 bit", []byte("P6\r\n1 1\r\n65535\n\x00\x01\x00\x02\x00\x03"), Info{PPM, 1, 1}},
	}
	for _, c := range good {
		got, err := DecodeHeader(c.data)
		if err != nil || got != c.want {
			t.Errorf("%s: DecodeHeader = %+v, %v; want %+v", c.name, got, err, c.want)
		}
		if f, err := Sniff(c.data); err != nil || f != c.want.Format {
			t.Errorf("%s: Sniff = %q, %v", c.name, f, err)
		}
	}
	if (Info{PNG, 1 << 16, 1 << 16}).Pixels() != 1<<32 {
		t.Error("Pixels must not overflow")
	}
	for _, i := range []Info{{PPM, 1 << 32, 1 << 32}, {PPM, 3037000500, 3037000500}, {PPM, math.MaxInt, 2}} {
		if i.Pixels() != math.MaxInt64 {
			t.Errorf("Pixels(%dx%d) = %d, want saturation", i.Width, i.Height, i.Pixels())
		}
	}
	if (Info{PPM, MaxDimension, MaxDimension}).Pixels() != int64(MaxDimension)*int64(MaxDimension) {
		t.Error("largest accepted dimensions must not saturate")
	}
	if (Info{PPM, -1, 5}).Pixels() != 0 {
		t.Error("non-positive dimensions")
	}

	bad := []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrUnknownFormat},
		{"text", []byte("hello world"), ErrUnknownFormat},
		{"gif", []byte("GIF89a\x01\x00\x01\x00"), ErrUnknownFormat},
		{"ppm ascii pgm", []byte("P2\n1 1\n255\n0"), ErrUnknownFormat},
		{"png truncated", pngData[:20], ErrInvalidHeader},
		{"png corrupt ihdr crc", append(append([]byte{}, pngData[:29]...), 0, 0, 0, 0), ErrInvalidHeader},
		{"jpeg truncated", jpegData[:4], ErrInvalidHeader},
		{"ppm truncated", []byte("P6 2 1"), ErrInvalidHeader},
		{"ppm unterminated", []byte("P6 2 1 255"), ErrInvalidHeader},
		{"ppm zero width", []byte("P6 0 1 255\n"), ErrInvalidHeader},
		{"ppm maxval zero", []byte("P6 1 1 0\n"), ErrInvalidHeader},
		{"ppm maxval large", []byte("P6 1 1 65536\n"), ErrInvalidHeader},
		{"ppm negative", []byte("P6 -1 1 255\n"), ErrInvalidHeader},
		{"ppm number too long", []byte("P6 12345678901 1 255\n"), ErrInvalidHeader},
		{"ppm unterminated comment", []byte("P3\n# no end"), ErrInvalidHeader},
		// Dimensions whose product would wrap int64 (to 0 or negative) are
		// rejected by the per-dimension bound.
		{"ppm wraps to zero", []byte("P6 4294967296 4294967296 255\n"), ErrInvalidHeader},
		{"ppm wraps negative", []byte("P6 3037000500 3037000500 255\n"), ErrInvalidHeader},
		{"ppm width over bound", []byte("P6 2147483648 1 255\n"), ErrInvalidHeader},
	}
	for _, c := range bad {
		if _, err := DecodeHeader(c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: DecodeHeader error = %v, want %v", c.name, err, c.want)
		}
	}
}

func TestFormats(t *testing.T) {
	for _, f := range Formats {
		got, ok := FromMediaType(f.MediaType())
		if !ok || got != f || !f.Valid() || f.Extension() == "" {
			t.Errorf("format %q round trip: %q %v", f, got, ok)
		}
	}
	if f, ok := FromMediaType("IMAGE/PNG"); !ok || f != PNG {
		t.Error("media types are case-insensitive")
	}
	for _, mt := range []string{"", "image/gif", "application/octet-stream", "image/x-portable-anymap"} {
		if _, ok := FromMediaType(mt); ok {
			t.Errorf("FromMediaType(%q) accepted", mt)
		}
	}
	if Format("gif").Valid() || Format("gif").MediaType() != "" || Format("gif").Extension() != "" {
		t.Error("unknown format accepted")
	}
}
