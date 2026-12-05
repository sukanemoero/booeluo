// Package media identifies the image formats accepted for staged mock
// uploads and reads their dimensions from the header only.
//
// Detection is by magic bytes, never by file name or the client's
// Content-Type alone. Only the header is decoded (png.DecodeConfig,
// jpeg.DecodeConfig and a small local parser for binary/ASCII PPM), so a
// huge or malicious pixel payload is never decompressed. The standard
// library image registry is not used: a format is accepted only when it is
// listed here.
package media

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"math"
	"slices"
	"strings"
)

// Format is an accepted image format.
type Format string

// Formats.
const (
	PNG  Format = "png"
	JPEG Format = "jpeg"
	PPM  Format = "ppm"
)

// Formats lists every supported format.
var Formats = []Format{PNG, JPEG, PPM}

// Valid reports whether f is supported.
func (f Format) Valid() bool { return slices.Contains(Formats, f) }

// MediaType returns the HTTP media type of f.
func (f Format) MediaType() string {
	switch f {
	case PNG:
		return "image/png"
	case JPEG:
		return "image/jpeg"
	case PPM:
		return "image/x-portable-pixmap"
	}
	return ""
}

// Extension returns the file extension (without dot) used for stored files.
func (f Format) Extension() string {
	switch f {
	case PNG:
		return "png"
	case JPEG:
		return "jpg"
	case PPM:
		return "ppm"
	}
	return ""
}

// FromMediaType maps a media type (without parameters, case-insensitive)
// to a format.
func FromMediaType(mt string) (Format, bool) {
	mt = strings.ToLower(mt)
	for _, f := range Formats {
		if f.MediaType() == mt {
			return f, true
		}
	}
	return "", false
}

// Errors.
var (
	// ErrUnknownFormat: the leading bytes are not a supported format.
	ErrUnknownFormat = errors.New("media: unknown image format")
	// ErrInvalidHeader: the header is malformed, truncated or describes an
	// empty image.
	ErrInvalidHeader = errors.New("media: invalid image header")
)

// Sniff identifies the format from the leading bytes.
func Sniff(b []byte) (Format, error) {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return PNG, nil
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		return JPEG, nil
	case len(b) >= 3 && b[0] == 'P' && (b[1] == '3' || b[1] == '6') && (isSpace(b[2]) || b[2] == '#'):
		// Netpbm allows a comment right after the magic number.
		return PPM, nil
	}
	return "", ErrUnknownFormat
}

// Info is the header information of an image.
type Info struct {
	Format Format
	Width  int
	Height int
}

// MaxDimension bounds the width and height of any accepted image (the
// largest 31-bit value, as the PNG specification allows).
const MaxDimension = 1<<31 - 1

// Pixels returns Width x Height, saturating at math.MaxInt64 (never
// overflowing) and 0 for non-positive dimensions.
func (i Info) Pixels() int64 {
	if i.Width <= 0 || i.Height <= 0 {
		return 0
	}
	w, h := int64(i.Width), int64(i.Height)
	if w > math.MaxInt64/h {
		return math.MaxInt64
	}
	return w * h
}

// DecodeHeader sniffs the format of header (the leading bytes of the
// content) and decodes the dimensions from it. header must hold the whole
// image header; a header that ends early yields ErrInvalidHeader.
func DecodeHeader(header []byte) (Info, error) {
	f, err := Sniff(header)
	if err != nil {
		return Info{}, err
	}
	var w, h int
	switch f {
	case PNG:
		c, err := png.DecodeConfig(bytes.NewReader(header))
		if err != nil {
			return Info{}, fmt.Errorf("%w: png: %v", ErrInvalidHeader, err)
		}
		w, h = c.Width, c.Height
	case JPEG:
		c, err := jpeg.DecodeConfig(bytes.NewReader(header))
		if err != nil {
			return Info{}, fmt.Errorf("%w: jpeg: %v", ErrInvalidHeader, err)
		}
		w, h = c.Width, c.Height
	case PPM:
		w, h, err = ppmHeader(header)
		if err != nil {
			return Info{}, err
		}
	}
	if w < 1 || h < 1 {
		return Info{}, fmt.Errorf("%w: empty image (%dx%d)", ErrInvalidHeader, w, h)
	}
	if w > MaxDimension || h > MaxDimension {
		return Info{}, fmt.Errorf("%w: dimensions %dx%d exceed %d", ErrInvalidHeader, w, h, MaxDimension)
	}
	return Info{Format: f, Width: w, Height: h}, nil
}

// maxPPMToken bounds a numeric header token (width, height, maxval).
const maxPPMToken = 10

// ppmHeader parses a Netpbm PPM header ("P3" ASCII or "P6" binary): magic,
// width, height and maxval separated by whitespace, with "#" comments up to
// the end of the line. The header must be followed by a whitespace byte.
func ppmHeader(b []byte) (w, h int, err error) {
	bad := func(why string) error { return fmt.Errorf("%w: ppm: %s", ErrInvalidHeader, why) }
	r := bufio.NewReader(bytes.NewReader(b[2:]))
	var vals [3]int
	for i := range vals {
		v, err := ppmNumber(r)
		if err != nil {
			return 0, 0, bad(err.Error())
		}
		vals[i] = v
	}
	// A single whitespace byte separates the header from the raster.
	c, err := r.ReadByte()
	if err != nil || !isSpace(c) {
		return 0, 0, bad("header is not terminated by whitespace")
	}
	if vals[2] < 1 || vals[2] > 65535 {
		return 0, 0, bad("maxval must be 1..65535")
	}
	return vals[0], vals[1], nil
}

// ppmNumber skips whitespace and comments, then reads a decimal number
// (stopping before the following byte).
func ppmNumber(r *bufio.Reader) (int, error) {
	for {
		c, err := r.ReadByte()
		if err != nil {
			return 0, errors.New("truncated header")
		}
		if isSpace(c) {
			continue
		}
		if c == '#' {
			for {
				c, err := r.ReadByte()
				if err != nil {
					return 0, errors.New("truncated comment")
				}
				if c == '\n' || c == '\r' {
					break
				}
			}
			continue
		}
		if c < '0' || c > '9' {
			return 0, errors.New("expected a decimal number")
		}
		n, digits := int(c-'0'), 1
		for {
			c, err := r.ReadByte()
			if err != nil {
				return 0, errors.New("truncated header")
			}
			if c < '0' || c > '9' {
				_ = r.UnreadByte()
				return n, nil
			}
			digits++
			if digits > maxPPMToken {
				return 0, errors.New("number too long")
			}
			n = n*10 + int(c-'0')
		}
	}
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}
