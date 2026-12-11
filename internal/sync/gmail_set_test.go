// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"reflect"
	"testing"
)

func TestCompactUIDs(t *testing.T) {
	got := compactUIDs([]UID{9, 3, 4, 5, 5, 7, 8, 1})
	want := UIDSet{{1, 1}, {3, 5}, {7, 9}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("compactUIDs = %v, want %v", got, want)
	}
	if compactUIDs(nil) != nil {
		t.Error("empty input should give no set")
	}
}
