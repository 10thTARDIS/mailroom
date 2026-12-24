// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"encoding/json"
	"regexp"
	"unicode"
	"unicode/utf8"

	"mailroom/internal/store"
)

// maxShortcutKeys bounds DeskPreferences.shortcuts.keys: about twice the
// commands the web app has.
const maxShortcutKeys = 100

// shortcutCommand is the form of a command name, such as "mail.archive". Which
// names exist is the clients' business: a server that knew them would refuse a
// newer client's.
var shortcutCommand = regexp.MustCompile(`^[a-z][A-Za-z]{0,31}\.[a-z][A-Za-z]{0,31}$`)

// parseShortcuts validates a whole shortcuts object. Both members are required,
// for parseQuietHours' reason.
//
// It checks what is true of any client: a key is one printable character that is
// not a digit or a space. Whether two commands clash depends on which screens
// they share, which only the client knows, so the client refuses those and
// ignores a saved set that has one.
func parseShortcuts(raw json.RawMessage) (store.Shortcuts, *SetError) {
	bad := func(why string) *SetError {
		return &SetError{Type: setInvalidProps, Description: "shortcuts: " + why, Properties: []string{"shortcuts"}}
	}
	var in struct {
		SingleKey *bool               `json:"singleKey"`
		Keys      *map[string]*string `json:"keys"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return store.Shortcuts{}, bad("must be an object with singleKey and keys")
	}
	if in.SingleKey == nil || in.Keys == nil {
		return store.Shortcuts{}, bad("singleKey and keys are both required")
	}
	if len(*in.Keys) > maxShortcutKeys {
		return store.Shortcuts{}, bad("keys holds at most 100 commands")
	}
	for command, key := range *in.Keys {
		if !shortcutCommand.MatchString(command) {
			return store.Shortcuts{}, bad("a command is two names joined by a dot, such as mail.archive")
		}
		if key == nil {
			continue
		}
		r, size := utf8.DecodeRuneInString(*key)
		if size == 0 || size != len(*key) || r == utf8.RuneError || !unicode.IsPrint(r) || unicode.IsSpace(r) || unicode.IsDigit(r) {
			return store.Shortcuts{}, bad("a key is one printable character that is not a digit or a space, or null for no key")
		}
	}
	return store.Shortcuts{SingleKey: *in.SingleKey, Keys: *in.Keys}, nil
}

func shortcutsObject(s store.Shortcuts) map[string]any {
	keys := s.Keys
	if keys == nil {
		keys = map[string]*string{}
	}
	return map[string]any{"singleKey": s.SingleKey, "keys": keys}
}
