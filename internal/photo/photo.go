// SPDX-License-Identifier: AGPL-3.0-only

// Package photo turns a picture nobody vouches for into a small JPEG of our own
// making (#343, ADR-072 section 1). Nothing of the file that came in is in what
// comes out but how it looks.
package photo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
)

const (
	// MaxBytes is how large a picture may come in.
	MaxBytes = 10 << 20
	// MaxPixels is checked against the header, before anything is decoded. A
	// decoded picture takes up to 8 bytes for each pixel (16-bit PNG).
	MaxPixels = 24_000_000
	// Side is the longest side of what comes out.
	Side = 512

	quality = 85
)

var (
	// ErrNotPhoto: it is not a JPEG, PNG or GIF, or it is broken.
	ErrNotPhoto = errors.New("photo: not a picture we read")
	// ErrTooLarge: too many bytes, or too many pixels.
	ErrTooLarge = errors.New("photo: too large")
)

// one lets a single picture be decoded at a time: each can take 200 MB.
var one = make(chan struct{}, 1)

// Clean returns the picture as a new JPEG, upright and at most Side on a side.
// What it is is told by its first bytes.
func Clean(raw []byte) (out []byte, err error) {
	if len(raw) > MaxBytes {
		return nil, ErrTooLarge
	}
	var config func() (image.Config, error)
	var decode func() (image.Image, error)
	turn := 1
	r := func() *bytes.Reader { return bytes.NewReader(raw) }
	switch {
	case bytes.HasPrefix(raw, []byte{0xFF, 0xD8, 0xFF}):
		config = func() (image.Config, error) { return jpeg.DecodeConfig(r()) }
		decode = func() (image.Image, error) { return jpeg.Decode(r()) }
		turn = orientation(raw)
	case bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")):
		config = func() (image.Config, error) { return png.DecodeConfig(r()) }
		decode = func() (image.Image, error) { return png.Decode(r()) }
	case bytes.HasPrefix(raw, []byte("GIF87a")), bytes.HasPrefix(raw, []byte("GIF89a")):
		config = func() (image.Config, error) { return gif.DecodeConfig(r()) }
		decode = func() (image.Image, error) { return gif.Decode(r()) } // the first frame
	default:
		return nil, ErrNotPhoto
	}
	c, err := config()
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return nil, ErrNotPhoto
	}
	if int64(c.Width)*int64(c.Height) > MaxPixels {
		return nil, ErrTooLarge
	}
	one <- struct{}{}
	defer func() { <-one }()
	img, err := decode()
	if err != nil {
		return nil, ErrNotPhoto
	}
	// A GIF's frame may be another size than its header says.
	if b := img.Bounds(); b.Empty() || int64(b.Dx())*int64(b.Dy()) > MaxPixels {
		return nil, ErrNotPhoto
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, upright(shrink(img), turn), &jpeg.Options{Quality: quality}); err != nil {
		return nil, fmt.Errorf("photo: write: %w", err)
	}
	return buf.Bytes(), nil
}

// shrink returns img on white, scaled so that no side is longer than Side. Each
// new pixel is the mean of the old ones it covers.
func shrink(img image.Image) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	nw, nh := w, h
	if long := max(w, h); long > Side {
		nw, nh = max(1, w*Side/long), max(1, h*Side/long)
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range nh {
		y0, y1 := y*h/nh, max(y*h/nh+1, (y+1)*h/nh)
		for x := range nw {
			x0, x1 := x*w/nw, max(x*w/nw+1, (x+1)*w/nw)
			var r, g, bl, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					// Alpha-premultiplied, so white shows through by what is missing.
					cr, cg, cb, ca := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					white := uint64(0xFFFF - ca)
					r, g, bl, n = r+uint64(cr)+white, g+uint64(cg)+white, bl+uint64(cb)+white, n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), 0xFF}) //nolint:gosec // a mean of 16-bit values
		}
	}
	return out
}

// upright undoes an EXIF orientation (2 to 8; anything else is upright already).
func upright(in *image.RGBA, turn int) *image.RGBA {
	if turn < 2 || turn > 8 {
		return in
	}
	w, h := in.Rect.Dx(), in.Rect.Dy()
	nw, nh := w, h
	if turn >= 5 {
		nw, nh = h, w
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := range h {
		for x := range w {
			nx, ny := x, y
			switch turn {
			case 2:
				nx = w - 1 - x
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				ny = h - 1 - y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			out.SetRGBA(nx, ny, in.RGBAAt(x, y))
		}
	}
	return out
}

// orientation reads the EXIF orientation of a JPEG, or 1. The bytes are hostile:
// every offset is checked, and only the first directory is looked at.
func orientation(b []byte) int {
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		marker, size := b[i+1], int(binary.BigEndian.Uint16(b[i+2:]))
		if marker == 0xFF { // fill
			i++
			continue
		}
		if marker == 0xDA || size < 2 || i+2+size > len(b) { // the picture itself
			return 1
		}
		seg := b[i+4 : i+2+size]
		i += 2 + size
		if marker != 0xE1 || !bytes.HasPrefix(seg, []byte("Exif\x00\x00")) || len(seg) < 14 {
			continue
		}
		tiff := seg[6:]
		var o binary.ByteOrder = binary.BigEndian
		if string(tiff[:2]) == "II" {
			o = binary.LittleEndian
		}
		at := int64(o.Uint32(tiff[4:]))
		if at+2 > int64(len(tiff)) {
			return 1
		}
		n := int64(o.Uint16(tiff[at:]))
		for e := at + 2; n > 0 && e+12 <= int64(len(tiff)); e, n = e+12, n-1 {
			if o.Uint16(tiff[e:]) == 0x0112 {
				return int(o.Uint16(tiff[e+8:]))
			}
		}
		return 1
	}
	return 1
}
