// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

// The server binary refuses every argument except --version, so a mistyped
// admin command or health probe can never start a second server against a
// live database (it did, twice, before this check existed).
func TestCheckArgs(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		version bool
		refused bool
	}{
		{nil, false, false},
		{[]string{}, false, false},
		{[]string{"--version"}, true, false},
		{[]string{"-version"}, true, false},
		{[]string{"version"}, true, false},
		{[]string{"healthcheck"}, false, true},
		{[]string{"readyz"}, false, true},
		{[]string{"placement-report", "-user-id", "x"}, false, true},
		{[]string{"--version", "extra"}, false, true},
		{[]string{""}, false, true},
	} {
		v, err := checkArgs(tc.args)
		if v != tc.version || (err != nil) != tc.refused {
			t.Errorf("checkArgs(%q) = %v, %v; want version=%v refused=%v", tc.args, v, err, tc.version, tc.refused)
		}
		if err != nil && !strings.Contains(err.Error(), "/mailroom-admin") {
			t.Errorf("checkArgs(%q): the refusal should point at /mailroom-admin: %v", tc.args, err)
		}
	}
}
