// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"

	"mailroom/internal/store"
)

func TestSignInReport(t *testing.T) {
	code := func(f func(*store.SignInVerdict)) signInRow {
		v := store.SignInVerdict{Code: true, Verified: true}
		f(&v)
		return signInRow{from: "a@shop.example", subject: "Your code", verdict: v}
	}
	found := []signInRow{
		code(func(*store.SignInVerdict) {}),
		code(func(*store.SignInVerdict) {}),
		code(func(v *store.SignInVerdict) { v.Verified = false }),
		code(func(v *store.SignInVerdict) { v.Warned = true }),
		code(func(v *store.SignInVerdict) { v.Stranger = true }),
		code(func(v *store.SignInVerdict) { v.Declined = true }),
	}
	var b strings.Builder
	printSignInReport(&b, 10, found, 0)
	got := strings.Join(strings.Fields(b.String()), " ")
	for _, want := range []string{"10 message(s) read, 6 recognized, from 1 sender(s)", " important 2 ",
		"not confirmed 1 ", "sender warning 1 ", "never wrote 1 ", "codes lower 1 "} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, b.String())
		}
	}
	if strings.Contains(got, "shop.example") {
		t.Error("the counts name a sender")
	}
	b.Reset()
	printSignInReport(&b, 10, found, 2)
	if n := strings.Count(b.String(), "shop.example"); n != 2 {
		t.Errorf("%d samples, want 2", n)
	}
}
