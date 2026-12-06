// Package imaging holds the local image primitives shared by the upload
// security gate and the image attributes module: a structural validator
// that walks PNG chunks and JPEG markers without decoding pixels, a bounded
// decoder, EXIF orientation, pixel statistics (attributes measurements),
// area-average resizing, crops/tiles (preprocessing profiles) and safe
// re-encoding.
//
// Only the Go standard library is used (image, image/png, image/jpeg). The
// functions here run on untrusted bytes; callers decode only inside the
// isolated imagebox child process (internal/infrastructure/imagebox), never
// in the API process. The structural validator itself never decompresses
// anything and is bounded by the input size.
package imaging

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"math"
)

// Format is a supported raster format.
type Format string

// Supported formats. The allowlist is deliberately small: the Booru stores
// PNG and JPEG, and the Go decoders for both are mature.
const (
	PNG  Format = "png"
	JPEG Format = "jpeg"
)

// Limits bound what an accepted image may contain. Zero fields are invalid
// (Validate); DefaultLimits returns the provisional defaults.
type Limits struct {
	// MaxBytes bounds the whole file.
	MaxBytes int64
	// MaxPixels bounds width x height (checked without overflow).
	MaxPixels int64
	// MaxDimension bounds width and height separately.
	MaxDimension int
	// MaxFrames bounds animation frames (1: still images only; APNG with
	// more frames is rejected).
	MaxFrames int
	// MaxMetadataBytes bounds the sum of all metadata payloads (PNG
	// ancillary chunks except tRNS/PLTE-like rendering data, JPEG APPn/COM
	// segments).
	MaxMetadataBytes int64
	// MaxSegments bounds the number of PNG chunks / JPEG markers walked.
	MaxSegments int
}

// DefaultLimits returns the provisional limits matching the current upload
// defaults (16 MiB, 16,777,216 pixels).
func DefaultLimits() Limits {
	return Limits{MaxBytes: 16 << 20, MaxPixels: 16 << 20, MaxDimension: 16384, MaxFrames: 1,
		MaxMetadataBytes: 1 << 20, MaxSegments: 65536}
}

// Validate checks the limits.
func (l Limits) Validate() error {
	if l.MaxBytes < 1 || l.MaxPixels < 1 || l.MaxDimension < 1 || l.MaxFrames < 1 || l.MaxMetadataBytes < 0 || l.MaxSegments < 8 {
		return errors.New("imaging: limits must be positive (max segments >= 8)")
	}
	if l.MaxDimension > 1<<20 {
		return errors.New("imaging: max dimension must be at most 1048576")
	}
	return nil
}

// Rejection kinds (Problem.Kind).
const (
	// KindUnsupported: not a supported image format.
	KindUnsupported = "unsupported_type"
	// KindInvalid: malformed, truncated or structurally inconsistent.
	KindInvalid = "invalid_image"
	// KindLimit: exceeds a resource limit.
	KindLimit = "resource_limit"
	// KindSuspicious: contains content that has no place in an image
	// (embedded archive/executable/script markers in metadata).
	KindSuspicious = "suspicious"
)

// Problem is a typed structural rejection. Code is a fixed machine code
// (never derived from the input); Detail is safe diagnostic text.
type Problem struct {
	Kind   string
	Code   string
	Detail string
}

func (p *Problem) Error() string {
	if p.Detail == "" {
		return fmt.Sprintf("imaging: %s: %s", p.Kind, p.Code)
	}
	return fmt.Sprintf("imaging: %s: %s: %s", p.Kind, p.Code, p.Detail)
}

func problem(kind, code, format string, a ...any) *Problem {
	return &Problem{Kind: kind, Code: code, Detail: fmt.Sprintf(format, a...)}
}

// AsProblem returns the *Problem in err's chain, if any.
func AsProblem(err error) (*Problem, bool) {
	var p *Problem
	ok := errors.As(err, &p)
	return p, ok
}

// Structure is what the structural walk established about an image.
type Structure struct {
	Format Format
	Width  int
	Height int
	// Frames is 1 for still images (APNG: the acTL frame count).
	Frames int
	// MetadataBytes is the total metadata payload size.
	MetadataBytes int64
	// Segments is the number of chunks/markers walked.
	Segments int
	// ExifOrientation is the EXIF orientation tag (1..8; 1 when absent or
	// unreadable).
	ExifOrientation int
	// HasICC reports an embedded ICC profile (iCCP / APP2 ICC_PROFILE).
	HasICC bool
	// SRGB reports an explicit sRGB chunk (PNG).
	SRGB bool
	// Gamma is the PNG gAMA value x 100000 (0 when absent).
	Gamma uint32
	// AlphaChannel reports a declared alpha channel or tRNS transparency.
	AlphaChannel bool
	// BitDepth is the PNG bit depth or the JPEG sample precision.
	BitDepth int
	// ColorType is the PNG color type (0,2,3,4,6) or the JPEG component
	// count.
	ColorType int
	// Progressive reports a progressive JPEG or interlaced PNG.
	Progressive bool
	// PaddingBytes counts tolerated trailing padding (0x00/0xFF) after the
	// end of a JPEG.
	PaddingBytes int
}

// Pixels returns Width x Height without overflow (saturating).
func (s Structure) Pixels() int64 { return pixels(s.Width, s.Height) }

func pixels(w, h int) int64 {
	if w <= 0 || h <= 0 {
		return 0
	}
	if int64(w) > math.MaxInt64/int64(h) {
		return math.MaxInt64
	}
	return int64(w) * int64(h)
}

// MaxTrailingPadding bounds the zero/0xFF padding tolerated after a JPEG
// end-of-image marker (some encoders pad to a block size). Any other byte
// after the image end is rejected (trailing_data): it is the classic
// polyglot/appended-archive construction.
const MaxTrailingPadding = 4096

// suspiciousMarkers are byte sequences that have no place in image
// metadata. They are only searched in metadata payloads (text chunks, APPn,
// COM), never in compressed pixel data, where any short sequence occurs by
// chance.
var suspiciousMarkers = [][]byte{
	[]byte("<?php"), []byte("<script"), []byte("<SCRIPT"), []byte("<html"), []byte("<HTML"),
	[]byte("<iframe"), []byte("<svg"), []byte("PK\x03\x04"), []byte("%PDF-"), []byte("\x7fELF"),
	[]byte("MZ\x90\x00"), []byte("Rar!\x1a\x07"), []byte("7z\xbc\xaf\x27\x1c"), []byte("#!/"),
}

func checkSuspicious(where string, b []byte) error {
	for _, m := range suspiciousMarkers {
		if bytes.Contains(b, m) {
			return problem(KindSuspicious, "suspicious_metadata", "%s contains an embedded non-image marker", where)
		}
	}
	return nil
}

// Inspect walks the structure of data under l. It never decodes pixels.
// A nil error means the bytes are a structurally valid, supported image
// within the limits; it does not mean the pixel data decodes (Decode
// checks that) and it is not malware clearance.
func Inspect(data []byte, l Limits) (Structure, error) {
	if err := l.Validate(); err != nil {
		return Structure{}, err
	}
	if len(data) == 0 {
		return Structure{}, problem(KindInvalid, "empty", "no bytes")
	}
	if int64(len(data)) > l.MaxBytes {
		return Structure{}, problem(KindLimit, "too_many_bytes", "%d bytes exceed %d", len(data), l.MaxBytes)
	}
	var (
		s   Structure
		err error
	)
	switch {
	case bytes.HasPrefix(data, pngSignature):
		s, err = inspectPNG(data, l)
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		s, err = inspectJPEG(data, l)
	default:
		return Structure{}, problem(KindUnsupported, "unknown_format", "leading bytes are not PNG or JPEG")
	}
	if err != nil {
		return Structure{}, err
	}
	if s.Width < 1 || s.Height < 1 {
		return Structure{}, problem(KindInvalid, "empty_image", "%dx%d", s.Width, s.Height)
	}
	if s.Width > l.MaxDimension || s.Height > l.MaxDimension {
		return Structure{}, problem(KindLimit, "dimension_limit", "%dx%d exceeds %d", s.Width, s.Height, l.MaxDimension)
	}
	if s.Pixels() > l.MaxPixels {
		return Structure{}, problem(KindLimit, "pixel_limit", "%d pixels exceed %d", s.Pixels(), l.MaxPixels)
	}
	if s.Frames > l.MaxFrames {
		return Structure{}, problem(KindLimit, "frame_limit", "%d frames exceed %d", s.Frames, l.MaxFrames)
	}
	if s.MetadataBytes > l.MaxMetadataBytes {
		return Structure{}, problem(KindLimit, "metadata_limit", "%d metadata bytes exceed %d", s.MetadataBytes, l.MaxMetadataBytes)
	}
	if s.ExifOrientation < 1 || s.ExifOrientation > 8 {
		s.ExifOrientation = 1
	}
	return s, nil
}

// --- PNG -------------------------------------------------------------------

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// pngRendering are ancillary chunks that affect rendering and are not
// counted as metadata; every other ancillary chunk is metadata.
var pngRendering = map[string]bool{"tRNS": true, "gAMA": true, "cHRM": true, "sRGB": true, "sBIT": true,
	"bKGD": true, "pHYs": true, "cICP": true, "mDCV": true, "cLLI": true, "hIST": true}

// pngText are chunks whose payload is searched for suspicious markers.
var pngText = map[string]bool{"tEXt": true, "iTXt": true, "zTXt": true, "eXIf": true, "iCCP": true, "sPLT": true}

func inspectPNG(data []byte, l Limits) (Structure, error) {
	s := Structure{Format: PNG, Frames: 1, ExifOrientation: 1}
	p := len(pngSignature)
	seenIDAT, idatDone, seenPLTE, seenIEND := false, false, false, false
	for !seenIEND {
		if s.Segments >= l.MaxSegments {
			return s, problem(KindLimit, "segment_limit", "more than %d chunks", l.MaxSegments)
		}
		if len(data)-p < 12 {
			return s, problem(KindInvalid, "png_truncated", "chunk header at %d", p)
		}
		n := binary.BigEndian.Uint32(data[p:])
		if n > 1<<31-1 || int64(n) > int64(len(data)-p-12) {
			return s, problem(KindInvalid, "png_truncated", "chunk length %d exceeds the remaining bytes", n)
		}
		typ := data[p+4 : p+8]
		for _, c := range typ {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
				return s, problem(KindInvalid, "png_chunk_type", "invalid chunk type")
			}
		}
		body := data[p+8 : p+8+int(n)]
		crc := binary.BigEndian.Uint32(data[p+8+int(n):])
		if crc32.ChecksumIEEE(data[p+4:p+8+int(n)]) != crc {
			return s, problem(KindInvalid, "png_crc", "chunk %q has a bad CRC", typ)
		}
		name := string(typ)
		if s.Segments == 0 && name != "IHDR" {
			return s, problem(KindInvalid, "png_ihdr_missing", "first chunk is not IHDR")
		}
		s.Segments++
		p += 12 + int(n)
		if seenIDAT && name != "IDAT" {
			idatDone = true
		}
		switch name {
		case "IHDR":
			if s.Segments != 1 || n != 13 {
				return s, problem(KindInvalid, "png_ihdr", "IHDR must come first with 13 bytes")
			}
			w, h := binary.BigEndian.Uint32(body), binary.BigEndian.Uint32(body[4:])
			if w == 0 || h == 0 || w > 1<<31-1 || h > 1<<31-1 {
				return s, problem(KindInvalid, "png_ihdr", "invalid dimensions")
			}
			s.Width, s.Height = int(w), int(h)
			s.BitDepth, s.ColorType = int(body[8]), int(body[9])
			if !validPNGDepth(s.ColorType, s.BitDepth) || body[10] != 0 || body[11] != 0 || body[12] > 1 {
				return s, problem(KindInvalid, "png_ihdr", "invalid color type, depth or method")
			}
			s.Progressive = body[12] == 1
			s.AlphaChannel = s.ColorType == 4 || s.ColorType == 6
		case "PLTE":
			if seenPLTE || seenIDAT || n == 0 || n%3 != 0 || n > 768 {
				return s, problem(KindInvalid, "png_plte", "invalid palette")
			}
			seenPLTE = true
		case "IDAT":
			if idatDone {
				return s, problem(KindInvalid, "png_idat_split", "IDAT chunks are not consecutive")
			}
			if s.ColorType == 3 && !seenPLTE {
				return s, problem(KindInvalid, "png_plte_missing", "indexed image without palette")
			}
			seenIDAT = true
		case "IEND":
			if n != 0 || !seenIDAT {
				return s, problem(KindInvalid, "png_iend", "IEND before image data or with a payload")
			}
			seenIEND = true
		case "acTL":
			if n != 8 {
				return s, problem(KindInvalid, "png_actl", "invalid acTL")
			}
			f := binary.BigEndian.Uint32(body)
			if f == 0 || f > 1<<20 {
				return s, problem(KindInvalid, "png_actl", "invalid frame count")
			}
			s.Frames = int(f)
		case "fcTL", "fdAT":
			s.MetadataBytes += int64(n)
		default:
			if typ[0]&0x20 == 0 {
				return s, problem(KindUnsupported, "png_critical_chunk", "unknown critical chunk")
			}
			switch name {
			case "tRNS":
				s.AlphaChannel = true
			case "sRGB":
				s.SRGB = true
			case "gAMA":
				if n == 4 {
					s.Gamma = binary.BigEndian.Uint32(body)
				}
			case "iCCP":
				s.HasICC = true
			case "eXIf":
				s.ExifOrientation = exifOrientation(body)
			}
			if !pngRendering[name] {
				s.MetadataBytes += int64(n)
			}
			// Every non-rendering ancillary payload is searched; the
			// compressed ones (zTXt, iCCP, compressed iTXt) only in their
			// uncompressed parts (keyword), which is all we can see without
			// inflating attacker data.
			if pngText[name] || !pngRendering[name] {
				if err := checkSuspicious("png "+name, body); err != nil {
					return s, err
				}
			}
		}
	}
	if p != len(data) {
		return s, problem(KindInvalid, "trailing_data", "%d bytes after IEND", len(data)-p)
	}
	return s, nil
}

func validPNGDepth(ct, d int) bool {
	switch ct {
	case 0:
		return d == 1 || d == 2 || d == 4 || d == 8 || d == 16
	case 3:
		return d == 1 || d == 2 || d == 4 || d == 8
	case 2, 4, 6:
		return d == 8 || d == 16
	}
	return false
}

// --- JPEG ------------------------------------------------------------------

func inspectJPEG(data []byte, l Limits) (Structure, error) {
	s := Structure{Format: JPEG, Frames: 1, ExifOrientation: 1}
	p := 2 // after SOI
	seenSOF, seenSOS, seenEOI := false, false, false
	for !seenEOI {
		if s.Segments >= l.MaxSegments {
			return s, problem(KindLimit, "segment_limit", "more than %d markers", l.MaxSegments)
		}
		// Marker: one or more 0xFF fill bytes, then the marker code.
		if p >= len(data) || data[p] != 0xff {
			return s, problem(KindInvalid, "jpeg_marker", "expected a marker at %d", p)
		}
		for p < len(data) && data[p] == 0xff {
			p++
		}
		if p >= len(data) {
			return s, problem(KindInvalid, "jpeg_truncated", "marker at end of data")
		}
		m := data[p]
		p++
		s.Segments++
		switch {
		case m == 0xd9: // EOI
			if !seenSOS {
				return s, problem(KindInvalid, "jpeg_no_scan", "EOI before any scan")
			}
			seenEOI = true
			continue
		case m == 0xd8 || m == 0x00:
			return s, problem(KindInvalid, "jpeg_marker", "unexpected marker 0x%02x", m)
		case m >= 0xd0 && m <= 0xd7 || m == 0x01: // RSTn/TEM outside scan: no payload
			continue
		}
		if len(data)-p < 2 {
			return s, problem(KindInvalid, "jpeg_truncated", "segment length")
		}
		n := int(binary.BigEndian.Uint16(data[p:]))
		if n < 2 || n > len(data)-p {
			return s, problem(KindInvalid, "jpeg_truncated", "segment length %d", n)
		}
		body := data[p+2 : p+n]
		p += n
		switch {
		case m == 0xc0 || m == 0xc1 || m == 0xc2: // baseline, extended, progressive (Huffman)
			if seenSOF {
				return s, problem(KindInvalid, "jpeg_multiple_frames", "more than one SOF")
			}
			if len(body) < 6 {
				return s, problem(KindInvalid, "jpeg_sof", "short SOF")
			}
			seenSOF = true
			s.BitDepth = int(body[0])
			s.Height = int(binary.BigEndian.Uint16(body[1:]))
			s.Width = int(binary.BigEndian.Uint16(body[3:]))
			s.ColorType = int(body[5])
			s.Progressive = m == 0xc2
			if s.BitDepth != 8 || (s.ColorType != 1 && s.ColorType != 3 && s.ColorType != 4) || len(body) != 6+3*s.ColorType {
				return s, problem(KindUnsupported, "jpeg_sof", "unsupported precision or component count")
			}
			if s.Height == 0 {
				return s, problem(KindUnsupported, "jpeg_dnl", "height defined by DNL is not supported")
			}
		case m >= 0xc3 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc:
			return s, problem(KindUnsupported, "jpeg_coding", "unsupported JPEG coding process 0x%02x", m)
		case m == 0xda: // SOS, then entropy-coded data up to the next marker
			if !seenSOF {
				return s, problem(KindInvalid, "jpeg_sos", "scan before frame header")
			}
			seenSOS = true
			q, err := skipEntropy(data, p)
			if err != nil {
				return s, err
			}
			p = q
		case m >= 0xe0 && m <= 0xef || m == 0xfe: // APPn, COM
			s.MetadataBytes += int64(len(body))
			if err := checkSuspicious(fmt.Sprintf("jpeg segment 0x%02x", m), body); err != nil {
				return s, err
			}
			if m == 0xe1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) && s.ExifOrientation == 1 {
				s.ExifOrientation = exifOrientation(body[6:])
			}
			if m == 0xe2 && bytes.HasPrefix(body, []byte("ICC_PROFILE\x00")) {
				s.HasICC = true
			}
		}
	}
	rest := data[p:]
	for _, b := range rest {
		if b != 0x00 && b != 0xff {
			return s, problem(KindInvalid, "trailing_data", "%d bytes after EOI", len(rest))
		}
	}
	if len(rest) > MaxTrailingPadding {
		return s, problem(KindInvalid, "trailing_data", "%d padding bytes after EOI", len(rest))
	}
	s.PaddingBytes = len(rest)
	return s, nil
}

// skipEntropy returns the offset of the first marker after entropy-coded
// data starting at p (0xFF00 stuffing and RSTn are part of the data).
func skipEntropy(data []byte, p int) (int, error) {
	for p < len(data)-1 {
		i := bytes.IndexByte(data[p:], 0xff)
		if i < 0 {
			break
		}
		p += i
		if p+1 >= len(data) {
			break
		}
		next := data[p+1]
		switch {
		case next == 0x00 || next >= 0xd0 && next <= 0xd7 || next == 0xff:
			p++
			if next != 0xff {
				p++
			}
		default:
			return p, nil
		}
	}
	return 0, problem(KindInvalid, "jpeg_truncated", "entropy-coded data without an end marker")
}

// exifOrientation reads tag 0x0112 from IFD0 of a TIFF-structured EXIF
// payload. Any inconsistency yields 1 (no rotation): orientation is a
// presentation hint, never a reason to trust other metadata.
func exifOrientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(b[:4]) {
	case "II*\x00":
		bo = binary.LittleEndian
	case "MM\x00*":
		bo = binary.BigEndian
	default:
		return 1
	}
	off := int64(bo.Uint32(b[4:]))
	if off < 8 || off+2 > int64(len(b)) {
		return 1
	}
	n := int64(bo.Uint16(b[off:]))
	for i := int64(0); i < n && i < 512; i++ {
		e := off + 2 + 12*i
		if e+12 > int64(len(b)) {
			return 1
		}
		if bo.Uint16(b[e:]) == 0x0112 && bo.Uint16(b[e+2:]) == 3 && bo.Uint32(b[e+4:]) == 1 {
			v := int(bo.Uint16(b[e+8:]))
			if v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}
