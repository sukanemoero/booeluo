package imaging

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
)

// Decode inspects data under l and decodes its pixels with the standard
// library decoder of the sniffed format. The header dimensions are checked
// against the limits before any pixel buffer is allocated, and the decoded
// bounds must equal the structural walk's dimensions. Run it only inside
// the isolated imagebox child: a decoder bug must not reach a trusted
// process.
func Decode(data []byte, l Limits) (image.Image, Structure, error) {
	s, err := Inspect(data, l)
	if err != nil {
		return nil, Structure{}, err
	}
	var cfg image.Config
	switch s.Format {
	case PNG:
		cfg, err = png.DecodeConfig(bytes.NewReader(data))
	case JPEG:
		cfg, err = jpeg.DecodeConfig(bytes.NewReader(data))
	}
	if err != nil {
		return nil, s, problem(KindInvalid, "header_decode", "%v", err)
	}
	if cfg.Width != s.Width || cfg.Height != s.Height {
		return nil, s, problem(KindInvalid, "dimension_mismatch", "decoder header %dx%d, structure %dx%d", cfg.Width, cfg.Height, s.Width, s.Height)
	}
	var img image.Image
	switch s.Format {
	case PNG:
		img, err = png.Decode(bytes.NewReader(data))
	case JPEG:
		img, err = jpeg.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, s, problem(KindInvalid, "pixel_decode", "%v", err)
	}
	if b := img.Bounds(); b.Dx() != s.Width || b.Dy() != s.Height {
		return nil, s, problem(KindInvalid, "dimension_mismatch", "decoded %dx%d", b.Dx(), b.Dy())
	}
	return img, s, nil
}

// NRGBA64 converts img to a non-premultiplied 16-bit image with origin
// (0,0). Common decoder outputs take a typed fast path; others go through
// the color model.
func NRGBA64(img image.Image) *image.NRGBA64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA64(image.Rect(0, 0, w, h))
	put := func(x, y int, r, g, bb, a uint16) {
		i := y*out.Stride + x*8
		p := out.Pix[i : i+8 : i+8]
		p[0], p[1] = byte(r>>8), byte(r)
		p[2], p[3] = byte(g>>8), byte(g)
		p[4], p[5] = byte(bb>>8), byte(bb)
		p[6], p[7] = byte(a>>8), byte(a)
	}
	switch src := img.(type) {
	case *image.NRGBA64:
		for y := 0; y < h; y++ {
			copy(out.Pix[y*out.Stride:y*out.Stride+w*8], src.Pix[src.PixOffset(b.Min.X, b.Min.Y+y):])
		}
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			row := src.Pix[src.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := 0; x < w; x++ {
				q := row[x*4 : x*4+4 : x*4+4]
				put(x, y, uint16(q[0])*0x101, uint16(q[1])*0x101, uint16(q[2])*0x101, uint16(q[3])*0x101)
			}
		}
	case *image.Gray:
		for y := 0; y < h; y++ {
			row := src.Pix[src.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := 0; x < w; x++ {
				v := uint16(row[x]) * 0x101
				put(x, y, v, v, v, 0xffff)
			}
		}
	case *image.YCbCr:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				yi, ci := src.YOffset(b.Min.X+x, b.Min.Y+y), src.COffset(b.Min.X+x, b.Min.Y+y)
				r, g, bb := color.YCbCrToRGB(src.Y[yi], src.Cb[ci], src.Cr[ci])
				put(x, y, uint16(r)*0x101, uint16(g)*0x101, uint16(bb)*0x101, 0xffff)
			}
		}
	default:
		// Premultiplied or other models: convert through color.NRGBA64Model
		// (which un-premultiplies).
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := color.NRGBA64Model.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
				put(x, y, c.R, c.G, c.B, c.A)
			}
		}
	}
	return out
}

// Orient returns m transformed by EXIF orientation o (1..8) so that it is
// in display orientation. Orientation 1 (or an invalid value) returns m.
func Orient(m *image.NRGBA64, o int) *image.NRGBA64 {
	if o <= 1 || o > 8 {
		return m
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	out := image.NewNRGBA64(image.Rect(0, 0, ow, oh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2: // mirror horizontal
				dx, dy = w-1-x, y
			case 3: // rotate 180
				dx, dy = w-1-x, h-1-y
			case 4: // mirror vertical
				dx, dy = x, h-1-y
			case 5: // transpose
				dx, dy = y, x
			case 6: // rotate 90 CW
				dx, dy = h-1-y, x
			case 7: // transverse
				dx, dy = h-1-y, w-1-x
			case 8: // rotate 90 CCW
				dx, dy = y, w-1-x
			}
			si, di := y*m.Stride+x*8, dy*out.Stride+dx*8
			copy(out.Pix[di:di+8], m.Pix[si:si+8])
		}
	}
	return out
}

// OrientedSize returns the display size of a w x h image under EXIF
// orientation o.
func OrientedSize(w, h, o int) (int, int) {
	if o >= 5 && o <= 8 {
		return h, w
	}
	return w, h
}
