// SPDX-License-Identifier: AGPL-3.0-only

package photo

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"sync"
	"testing"
	"time"
)

// corners is a picture with a color of its own in each corner: red, green, blue
// and black, clockwise from the top left.
func corners(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0xFF, 0, 0, 0xFF}
			switch right, low := x >= w/2, y >= h/2; {
			case right && low:
				c = color.RGBA{0, 0, 0xFF, 0xFF}
			case right:
				c = color.RGBA{0, 0xFF, 0, 0xFF}
			case low:
				c = color.RGBA{0, 0, 0, 0xFF}
			}
			m.SetRGBA(x, y, c)
		}
	}
	return m
}

// see names the corners of a cleaned picture, clockwise from the top left.
func see(t *testing.T, raw []byte) (string, image.Rectangle) {
	t.Helper()
	m, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	b := m.Bounds()
	out := ""
	for _, p := range [][2]int{{b.Dx() / 8, b.Dy() / 8}, {b.Dx() * 7 / 8, b.Dy() / 8}, {b.Dx() * 7 / 8, b.Dy() * 7 / 8}, {b.Dx() / 8, b.Dy() * 7 / 8}} {
		r, g, bl, _ := m.At(p[0], p[1]).RGBA()
		switch hi := uint32(0xB000); {
		case r > hi && g > hi && bl > hi:
			out += "W"
		case r > hi:
			out += "R"
		case g > hi:
			out += "G"
		case bl > hi:
			out += "B"
		default:
			out += "K"
		}
	}
	return out, b
}

func asJPEG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type order interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

// withEXIF puts an EXIF block with an orientation and a tell-tale in a JPEG.
func withEXIF(raw []byte, order order, turn uint16) []byte {
	tiff := []byte("MM\x00*")
	if order.String() == "LittleEndian" {
		tiff = []byte("II*\x00")
	}
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 1)
	tiff = order.AppendUint16(tiff, 0x0112)
	tiff = order.AppendUint16(tiff, 3)
	tiff = order.AppendUint32(tiff, 1)
	tiff = order.AppendUint16(tiff, turn)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	seg = append(seg, "GPS: SECRET PLACE"...)
	out := append([]byte{}, raw[:2]...)
	out = append(out, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2)) //nolint:gosec // small
	out = append(out, seg...)
	return append(out, raw[2:]...)
}

func TestCleanReadsAndShrinks(t *testing.T) {
	var p, g bytes.Buffer
	if err := png.Encode(&p, corners(1000, 500)); err != nil {
		t.Fatal(err)
	}
	if err := gif.Encode(&g, corners(40, 80), nil); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		raw  []byte
		w, h int
	}{
		"jpeg": {asJPEG(t, corners(500, 2000)), 128, 512},
		"png":  {p.Bytes(), 512, 256},
		"gif":  {g.Bytes(), 40, 80}, // never made larger
	} {
		out, err := Clean(t.Context(), "ada", c.raw)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got, b := see(t, out); got != "RGBK" || b.Dx() != c.w || b.Dy() != c.h {
			t.Errorf("%s: %s %v, want RGBK %dx%d", name, got, b, c.w, c.h)
		}
	}
	// A line one pixel high is still a picture.
	if out, err := Clean(t.Context(), "ada", asJPEG(t, corners(4000, 1))); err != nil {
		t.Error(err)
	} else if _, b := see(t, out); b.Dx() != 512 || b.Dy() != 1 {
		t.Errorf("a line: %v", b)
	}
	// What is transparent is white.
	p.Reset()
	if err := png.Encode(&p, image.NewNRGBA(image.Rect(0, 0, 20, 20))); err != nil {
		t.Fatal(err)
	}
	if out, err := Clean(t.Context(), "ada", p.Bytes()); err != nil {
		t.Error(err)
	} else if got, _ := see(t, out); got != "WWWW" {
		t.Errorf("transparent: %s", got)
	}
}

func TestCleanTurnsUprightAndKeepsNoMetadata(t *testing.T) {
	plain := asJPEG(t, corners(80, 40))
	for turn, want := range map[uint16]string{0: "RGBK", 1: "RGBK", 2: "GRKB", 3: "BKRG", 4: "KBGR", 5: "RKBG", 6: "KRGB", 7: "BGRK", 8: "GBKR", 9: "RGBK"} {
		for _, order := range []order{binary.BigEndian, binary.LittleEndian} {
			raw := append(withEXIF(plain, order, turn), "SECRET TAIL"...)
			out, err := Clean(t.Context(), "ada", raw)
			if err != nil {
				t.Fatal(err)
			}
			got, b := see(t, out)
			if tall := turn >= 5 && turn <= 8; got != want || (b.Dy() > b.Dx()) != tall {
				t.Errorf("orientation %d %v: %s %v, want %s", turn, order, got, b, want)
			}
			if !bytes.Contains(raw, []byte("SECRET PLACE")) || bytes.Contains(out, []byte("SECRET")) || bytes.Contains(out, []byte("Exif")) {
				t.Error("something of the file came through")
			}
		}
	}
}

// bomb is a PNG of a few bytes that says it is w by h.
func bomb(w, h uint32) []byte { return bombOf(w, h, 8, 6) }

func bombOf(w, h uint32, depth, kind byte) []byte {
	out := []byte("\x89PNG\r\n\x1a\n")
	chunk := func(kind string, data []byte) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(data))) //nolint:gosec // small
		body := append([]byte(kind), data...)
		out = append(out, body...)
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
	}
	head := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	chunk("IHDR", append(head, depth, kind, 0, 0, 0))
	chunk("IDAT", nil)
	return out
}

// late puts a chunk before the header of a PNG.
func late(raw []byte) []byte {
	body := []byte("teXtx")
	out := binary.BigEndian.AppendUint32(append([]byte{}, raw[:8]...), 1)
	out = binary.BigEndian.AppendUint32(append(out, body...), crc32.ChecksumIEEE(body))
	return append(out, raw[8:]...)
}

func TestCleanRefuses(t *testing.T) {
	good := asJPEG(t, corners(60, 60))
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA64(image.Rect(0, 0, 9, 9))); err != nil {
		t.Fatal(err)
	}
	whole := b.Bytes()
	if _, err := Clean(t.Context(), "ada", whole); err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(late(whole))); err != nil {
		t.Fatalf("the decoder refuses a late header itself: %v", err)
	}
	for name, c := range map[string]struct {
		raw  []byte
		want error
	}{
		"nothing":        {nil, ErrNotPhoto},
		"svg":            {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), ErrNotPhoto},
		"html":           {[]byte("<html>"), ErrNotPhoto},
		"webp":           {[]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), ErrNotPhoto},
		"cut off":        {good[:len(good)/2], ErrNotPhoto},
		"only its start": {good[:3], ErrNotPhoto},
		"too many bytes": {append(append([]byte{}, good...), make([]byte, MaxBytes)...), ErrTooLarge},
		"a bomb":         {bomb(60000, 60000), ErrTooLarge},
		"a line bomb":    {bomb(1, 1<<31-1), ErrTooLarge},
		"one long row":   {bomb(24_000_000, 1), ErrTooLarge},
		"a long column":  {bomb(1, maxSide+1), ErrTooLarge},
		"16 bits":        {bombOf(4000, 3001, 16, 6), ErrTooLarge},
		"16 bits, gray":  {bombOf(4000, 3001, 16, 0), ErrTooLarge},
		"no size":        {bomb(0, 5), ErrNotPhoto},
		"a late header":  {late(whole), ErrNotPhoto},
	} {
		if out, err := Clean(t.Context(), "ada", c.raw); !errors.Is(err, c.want) || out != nil {
			t.Errorf("%s: %d bytes, %v, want %v", name, len(out), err, c.want)
		}
	}
	// The limit is on what the header says, not on the bytes: just under it, the
	// same file is read as far as it goes, and is broken.
	if _, err := Clean(t.Context(), "ada", bomb(4000, 6000)); !errors.Is(err, ErrNotPhoto) {
		t.Errorf("at the limit: %v", err)
	}
}

func FuzzClean(f *testing.F) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, corners(16, 8), nil); err != nil {
		f.Fatal(err)
	}
	f.Add(withEXIF(b.Bytes(), binary.LittleEndian, 6))
	f.Add(withEXIF(b.Bytes(), binary.BigEndian, 3))
	f.Add(bomb(10, 10))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 1<<16 {
			return
		}
		out, err := Clean(t.Context(), "ada", raw)
		if err != nil {
			return
		}
		c, err := jpeg.DecodeConfig(bytes.NewReader(out))
		if err != nil || c.Width > Side || c.Height > Side {
			t.Errorf("made %+v, %v", c, err)
		}
	})
}

// progressive is a picture of 8n by 8n in gray whose passes each say "nothing
// here" of every block, in a few bytes.
func progressive(n uint16, scans int) []byte {
	be := binary.BigEndian.AppendUint16
	out := []byte{0xFF, 0xD8, 0xFF, 0xDB, 0, 67, 0}
	out = append(out, bytes.Repeat([]byte{1}, 64)...)
	out = append(out, 0xFF, 0xC2, 0, 11, 8)
	out = append(be(be(out, 8*n), 8*n), 1, 1, 0x11, 0)
	// One code of one bit: DC says no difference, AC ends a run of 2^14 blocks or more.
	table := func(class, value byte) {
		out = append(out, 0xFF, 0xC4, 0, 20, class, 1)
		out = append(append(out, make([]byte, 15)...), value)
	}
	table(0x00, 0)
	table(0x10, 0xE0)
	blocks := int(n) * int(n)
	out = append(out, 0xFF, 0xDA, 0, 8, 1, 1, 0, 0, 0, 0)
	out = append(out, make([]byte, blocks/8+1)...)
	for range scans - 1 {
		out = append(out, 0xFF, 0xDA, 0, 8, 1, 1, 0, 1, 63, 0)
		out = append(out, make([]byte, (blocks>>14+1)*2+1)...)
	}
	return append(out, 0xFF, 0xD9)
}

func TestCleanBoundsTheWork(t *testing.T) {
	if _, err := jpeg.Decode(bytes.NewReader(progressive(16, maxScans+1))); err != nil {
		t.Fatalf("the decoder takes no such file, so this shows nothing: %v", err)
	}
	if _, err := Clean(t.Context(), "ada", progressive(16, maxScans)); err != nil {
		t.Errorf("%d passes: %v", maxScans, err)
	}
	if _, err := Clean(t.Context(), "ada", progressive(16, maxScans+1)); !errors.Is(err, ErrNotPhoto) {
		t.Errorf("%d passes: %v", maxScans+1, err)
	}
	// 16 megapixels: too many for a progressive one.
	if _, err := Clean(t.Context(), "ada", progressive(500, 2)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a large progressive picture: %v", err)
	}
	if _, err := Clean(t.Context(), "ada", bombOf(4000, 3000, 16, 6)); !errors.Is(err, ErrNotPhoto) {
		t.Errorf("16 bits at the limit: %v", err)
	}
	// Nobody waits for their turn after the caller has gone.
	one <- struct{}{}
	defer func() { <-one }()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := Clean(ctx, "ada", asJPEG(t, corners(20, 10))); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting: %v", err)
	}
}

// The bytes stop coming when time is up, which is what ends a slow decoder.
func TestTimedReaderEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	r := &timed{ctx, bytes.NewReader(make([]byte, 2000))}
	if n, err := r.Read(make([]byte, 2000)); n != 512 || err != nil {
		t.Fatal(n, err)
	}
	cancel()
	if _, err := r.Read(make([]byte, 2000)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// One person's pictures wait behind each other, and only one of them is in the line
// that everybody shares.
func TestQueueIsFair(t *testing.T) {
	hold, err := queue(t.Context(), "someone")
	if err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 8)
	var all sync.WaitGroup
	join := func(who string) {
		all.Go(func() {
			done, err := queue(t.Context(), who)
			if err != nil {
				t.Error(err)
				return
			}
			order <- who
			done()
		})
		time.Sleep(20 * time.Millisecond) // so that they come in this order
	}
	for range 5 {
		join("greedy")
	}
	join("ada")
	hold()
	all.Wait()
	if first, second := <-order, <-order; first != "greedy" || second != "ada" {
		t.Errorf("order: %s, %s, want ada second", first, second)
	}
	if len(line) != 0 {
		t.Errorf("%d left in line", len(line))
	}
}
