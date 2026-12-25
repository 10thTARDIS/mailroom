// SPDX-License-Identifier: AGPL-3.0-only

// Package photo turns a picture nobody vouches for into a small JPEG of our own
// making (#343, ADR-072 section 1). Nothing of the file that came in is in what
// comes out but how it looks.
package photo

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"sync"
	"time"
)

const (
	// MaxBytes is how large a picture may come in.
	MaxBytes = 10 << 20
	// MaxPixels is checked against the header, before anything is decoded. A
	// decoded picture takes up to 8 bytes for each pixel (16-bit PNG).
	MaxPixels = 24_000_000
	// maxHeavy is MaxPixels where the decoder keeps more: another 12 bytes for each
	// pixel of a progressive JPEG, and twice the picture for an interlaced PNG with
	// 16 bits a color.
	maxHeavy = 12_000_000
	// maxSide bounds each side: a PNG decoder also keeps two rows, so one long row
	// would cost several times what its pixels do.
	maxSide = 16_384
	// maxScans is how many passes over the picture a JPEG may ask for. Cameras and
	// programs write about ten. One takes a few bytes to ask for and goes over
	// every pixel, so a small file could keep the decoder busy for hours.
	maxScans = 100
	// maxTime ends the reading of one picture, whatever makes it slow.
	maxTime = 20 * time.Second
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

// one lets a single picture be decoded at a time: each can take 200 MB. A person
// has one in the line for it, so that nobody waits behind all of someone else's.
var (
	one  = make(chan struct{}, 1)
	mu   sync.Mutex
	line = map[string]*place{}
)

type place struct {
	turn  chan struct{}
	users int
}

// queue waits for who's turn and then for the decoder's. done gives both back.
func queue(ctx context.Context, who string) (done func(), err error) {
	mu.Lock()
	p := line[who]
	if p == nil {
		p = &place{turn: make(chan struct{}, 1)}
		line[who] = p
	}
	p.users++
	mu.Unlock()
	leave := func() {
		mu.Lock()
		defer mu.Unlock()
		if p.users--; p.users == 0 {
			delete(line, who)
		}
	}
	select {
	case p.turn <- struct{}{}:
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
	select {
	case one <- struct{}{}:
	case <-ctx.Done():
		<-p.turn
		leave()
		return nil, ctx.Err()
	}
	return func() { <-one; <-p.turn; leave() }, nil
}

// Clean returns the picture as a new JPEG, upright and at most Side on a side.
// What it is is told by its first bytes. It waits for its turn until ctx ends; who is
// whose picture it is.
func Clean(ctx context.Context, who string, raw []byte) (out []byte, err error) {
	if len(raw) > MaxBytes {
		return nil, ErrTooLarge
	}
	var config func() (image.Config, error)
	var decode func() (image.Image, error)
	turn, most := 1, int64(MaxPixels)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := func() io.Reader { return &timed{ctx, bytes.NewReader(raw)} }
	switch {
	case bytes.HasPrefix(raw, []byte{0xFF, 0xD8, 0xFF}):
		config = func() (image.Config, error) { return jpeg.DecodeConfig(r()) }
		decode = func() (image.Image, error) { return jpeg.Decode(r()) }
		turn = orientation(raw)
		scans, progressive := passes(raw)
		if scans > maxScans {
			return nil, ErrNotPhoto
		}
		if progressive {
			most = maxHeavy
		}
	case bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")):
		// The header comes first in a PNG, but the decoder takes one after other
		// chunks, where the check below would not find its bits.
		if len(raw) < 25 || string(raw[12:16]) != "IHDR" {
			return nil, ErrNotPhoto
		}
		config = func() (image.Config, error) { return png.DecodeConfig(r()) }
		decode = func() (image.Image, error) { return png.Decode(r()) }
		// The bits a color, from the header and not from the color model: a gray
		// picture with a transparent shade is decoded as one with colors.
		if raw[24] == 16 {
			most = maxHeavy
		}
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
	if max(c.Width, c.Height) > maxSide || int64(c.Width)*int64(c.Height) > most {
		return nil, ErrTooLarge
	}
	done, err := queue(ctx, who)
	if err != nil {
		return nil, err
	}
	defer done()
	defer time.AfterFunc(maxTime, cancel).Stop()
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

// timed is a reader that ends with its context, because a decoder can't be
// stopped in another way.
type timed struct {
	ctx context.Context
	r   io.Reader
}

func (t *timed) Read(p []byte) (int, error) {
	if err := t.ctx.Err(); err != nil {
		return 0, err
	}
	// A little at a time, so that it is asked often.
	return t.r.Read(p[:min(len(p), 512)])
}

// passes counts the scans of a JPEG up to its end, and says whether it is
// progressive. It finds the markers as image/jpeg does.
func passes(b []byte) (scans int, progressive bool) {
	for i := 2; i+1 < len(b); {
		if b[i] != 0xFF {
			i++
			continue
		}
		switch m := b[i+1]; {
		case m == 0xFF: // fill
			i++
			continue
		case m == 0xD9: // the end
			return scans, progressive
		case m == 0, m >= 0xD0 && m <= 0xD7: // within a scan
			i += 2
			continue
		case m == 0xDA:
			scans++
		case m == 0xC2:
			progressive = true
		}
		if i+3 >= len(b) {
			break
		}
		i += 2 + int(binary.BigEndian.Uint16(b[i+2:]))
	}
	return scans, progressive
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
