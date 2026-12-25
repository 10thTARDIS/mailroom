// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func photoCard(t *testing.T, version string, lines ...string) *Card {
	t.Helper()
	c, err := Parse([]byte("BEGIN:VCARD\r\nVERSION:" + version + "\r\nUID:a\r\nFN:Ann\r\n" + strings.Join(lines, "\r\n") + "\r\nREV:x\r\nEND:VCARD\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestPhotoReadsDataAndNamesALink(t *testing.T) {
	pic := []byte{0xFF, 0xD8, 0xFF, 1, 2, 3, 4}
	b64 := base64.StdEncoding.EncodeToString(pic)
	for name, c := range map[string]struct {
		version, line string
		data, link    bool
	}{
		"3.0":               {"3.0", "PHOTO;ENCODING=b;TYPE=JPEG:" + b64, true, false},
		"folded":            {"3.0", "PHOTO;ENCODING=b;TYPE=JPEG:" + b64[:4] + "\r\n  " + b64[4:], true, false},
		"BASE64":            {"3.0", "PHOTO;ENCODING=BASE64;TYPE=JPEG:" + b64, true, false},
		"without padding":   {"3.0", "PHOTO;ENCODING=b:" + strings.TrimRight(b64, "="), true, false},
		"Apple's":           {"3.0", "item1.PHOTO;X-ABCROP-RECTANGLE=ABClipRect_1&0&0&9&9&x==;ENCODING=b;TYPE=JPEG:" + b64, true, false},
		"4.0":               {"4.0", "PHOTO:data:image/jpeg;base64," + b64, true, false},
		"4.0, escaped":      {"4.0", `PHOTO:data:image/jpeg\;base64\,` + b64, true, false},
		"data in 3.0":       {"3.0", "PHOTO;VALUE=uri:data:image/jpeg;base64," + b64, true, false},
		"data, encoded":     {"4.0", "PHOTO:data:image/jpeg;base64," + strings.ReplaceAll(b64, "=", "%3D"), true, false},
		"a link":            {"3.0", "PHOTO;VALUE=uri:https://photos.example/a.jpg", false, true},
		"a link in 4.0":     {"4.0", "PHOTO:https://photos.example/a.jpg", false, true},
		"broken base64":     {"3.0", "PHOTO;ENCODING=b:!!!!", false, false},
		"empty":             {"3.0", "PHOTO;ENCODING=b:", false, false},
		"none":              {"3.0", "TITLE:x", false, false},
		"a link, then data": {"3.0", "PHOTO;VALUE=uri:https://photos.example/a.jpg\r\nPHOTO;ENCODING=b:" + b64, true, false},
	} {
		data, link := photoCard(t, c.version, c.line).Photo()
		if link != c.link || c.data != bytes.Equal(data, pic) || !c.data && data != nil {
			t.Errorf("%s: %v, link %t", name, data, link)
		}
	}
}

func TestEditPhotoChangesOnlyThePhoto(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 2, 3, 0, time.UTC)
	pic := bytes.Repeat([]byte{0xFF, 0xD8, 0xFF, 1, 2}, 60)
	for name, c := range map[string]struct {
		version  string
		in, gone []string
		starts   string
	}{
		"3.0, new":      {"3.0", []string{"X-ODD;A=b:kept"}, nil, "PHOTO;ENCODING=b;TYPE=JPEG:"},
		"4.0, new":      {"4.0", []string{"X-ODD;A=b:kept"}, nil, "PHOTO:data:image/jpeg;base64,"},
		"in its place":  {"3.0", []string{"item1.PHOTO;X-ABCROP-RECTANGLE=r;ENCODING=b;TYPE=PNG;PREF=1:AAAA", "item1.X-ABLabel:Me", "TITLE:t"}, []string{"CROP", "PNG"}, "item1.PHOTO;ENCODING=b;TYPE=JPEG;PREF=1:"},
		"for a link":    {"3.0", []string{"PHOTO;VALUE=uri:https://photos.example/a.jpg", "PHOTO;ENCODING=b:AAAA"}, []string{"photos.example", "AAAA"}, "PHOTO;ENCODING=b;TYPE=JPEG:"},
		"bare 2.1 type": {"3.0", []string{"PHOTO;JPEG;BASE64:AAAA"}, []string{"AAAA"}, "PHOTO;ENCODING=b;TYPE=JPEG:"},
	} {
		card := photoCard(t, c.version, c.in...)
		if card.NotUnderstood != "" {
			t.Fatalf("%s: %s", name, card.NotUnderstood)
		}
		before := string(card.Bytes())
		out, err := card.EditPhoto(pic, now)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(card.Bytes()) != before {
			t.Errorf("%s: the card itself changed", name)
		}
		got, _ := Parse(out)
		if data, _ := got.Photo(); !bytes.Equal(data, pic) || strings.Count(string(out), "PHOTO") != 1 || !strings.Contains(string(out), "\r\n"+c.starts) {
			t.Errorf("%s:\n%s", name, out)
		}
		for _, g := range c.gone {
			if strings.Contains(string(out), g) {
				t.Errorf("%s: %q is still there:\n%s", name, g, out)
			}
		}
		for _, l := range c.in {
			if !strings.Contains(l, "PHOTO") && !strings.Contains(string(out), l+"\r\n") {
				t.Errorf("%s: lost %q", name, l)
			}
		}
		for _, l := range strings.Split(string(out), "\r\n") {
			if len(l) > 75 {
				t.Errorf("%s: a line of %d bytes", name, len(l))
			}
		}
		none, err := got.EditPhoto(nil, now)
		if err != nil || strings.Contains(string(none), "PHOTO") || !strings.Contains(string(none), "FN:Ann\r\n") {
			t.Errorf("%s, removed: %v\n%s", name, err, none)
		}
	}
	if _, err := photoCard(t, "3.0", "BROKEN LINE").EditPhoto(pic, now); !errors.Is(err, ErrReadOnly) {
		t.Errorf("a card not understood: %v", err)
	}
}
