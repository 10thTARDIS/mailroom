// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestParseShortcuts(t *testing.T) {
	got, serr := parseShortcuts(json.RawMessage(`{"singleKey":false,"keys":{"mail.archive":"y","mail.trash":"é","app.compose":"/","mail.mute":null}}`))
	if serr != nil {
		t.Fatalf("a valid object was refused: %+v", serr)
	}
	if got.SingleKey || len(got.Keys) != 4 || *got.Keys["mail.archive"] != "y" || got.Keys["mail.mute"] != nil {
		t.Errorf("parsed %+v", got)
	}
}

// Validated before the store is touched: a nil tx panics if validation is skipped.
func TestDeskPreferencesShortcutsRejectsOtherValues(t *testing.T) {
	var many []string
	for i := range maxShortcutKeys + 1 {
		many = append(many, fmt.Sprintf(`"mail.%c%c":"y"`, 'a'+i/26, 'a'+i%26))
	}
	keys := func(s string) string { return `{"singleKey":true,"keys":{` + s + `}}` }
	for _, v := range []string{
		`null`, `true`, `[]`, `{}`,
		`{"singleKey":true}`, `{"keys":{}}`, `{"singleKey":null,"keys":{}}`, `{"singleKey":"yes","keys":{}}`, `{"singleKey":true,"keys":null}`,
		keys(`"archive":"y"`), keys(`"mail.archive.now":"y"`), keys(`"Mail.archive":"y"`), keys(`"":"y"`),
		keys(`"mail.archive":""`), keys(`"mail.archive":"yy"`), keys(`"mail.archive":"Enter"`), keys(`"mail.archive":" "`),
		keys(`"mail.archive":"1"`), keys(`"mail.archive":"\u0007"`), keys(`"mail.archive":"\u00a0"`), keys(`"mail.archive":7`),
		keys(strings.Join(many, ",")),
	} {
		serr := updateDeskPreferences(context.Background(), nil, json.RawMessage(`{"shortcuts":`+v+`}`))
		if serr == nil {
			t.Errorf("%s: accepted, want invalidProperties", v)
			continue
		}
		if serr.Type != setInvalidProps || len(serr.Properties) != 1 || serr.Properties[0] != "shortcuts" {
			t.Errorf("%s: got %+v, want invalidProperties naming shortcuts", v, serr)
		}
	}
}
