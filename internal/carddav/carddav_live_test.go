// SPDX-License-Identifier: AGPL-3.0-only

//go:build carddavlive

package carddav

// Against a real Radicale (scripts/carddav-live-test.sh): an independent
// implementation, so what it answers is not our own idea of the protocol. The
// server is the REAL guarded transport's target, over TLS, at a private address
// its name is listed for. A missing server fails these tests, never skips them.

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

func liveServer(t *testing.T) string {
	t.Helper()
	s := os.Getenv("MAILROOM_TEST_CARDDAV_SERVER")
	if s == "" {
		t.Fatal("MAILROOM_TEST_CARDDAV_SERVER is not set: run scripts/carddav-live-test.sh")
	}
	return s
}

func liveDiscover(t *testing.T, server, password string, private ...string) (Discovery, error) {
	t.Helper()
	c, err := NewClient(NewTransport(private), server, "ada", password, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c.Discover(context.Background())
}

func TestLiveDiscover(t *testing.T) {
	server := liveServer(t)
	base := "https://" + server
	// From the host alone, and from the address of one book.
	d, err := liveDiscover(t, server, "right-password", "radicale")
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(d.Books, func(a, b Book) int { return strings.Compare(a.URL, b.URL) })
	want := []Book{
		{URL: base + "/ada/company/", Name: "Company", ReadOnly: true},
		{URL: base + "/ada/friends/", Name: "Freunde & Familie"},
	}
	if d.Home != base+"/ada/" || !slices.Equal(d.Books, want) {
		t.Errorf("discovered %+v, want %+v (and not the calendar)", d, want)
	}
	d, err = liveDiscover(t, server+"/ada/friends/", "right-password", "radicale")
	if err != nil || !slices.Contains(d.Books, want[1]) {
		t.Errorf("from a book's own address: %+v, %v", d, err)
	}
}

func TestLiveRefusals(t *testing.T) {
	server := liveServer(t)
	_, err := liveDiscover(t, server, "wrong-password", "radicale")
	if !errors.Is(err, ErrPassword) || strings.Contains(err.Error(), "wrong-password") {
		t.Errorf("a wrong password: %v, want ErrPassword", err)
	}
	if _, err := liveDiscover(t, server, "right-password"); !errors.Is(err, ErrPrivateAddress) {
		t.Errorf("not on the operator's list: %v, want ErrPrivateAddress", err)
	}
}
