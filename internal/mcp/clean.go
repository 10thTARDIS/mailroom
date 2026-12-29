// SPDX-License-Identifier: AGPL-3.0-only

package mcp

import "mailroom/internal/mailtext"

// cleanValue cleans every string in a decoded JSON value, map keys included,
// so no field of any tool's output can carry the characters mailtext.Clean removes.
func cleanValue(v any) any {
	switch t := v.(type) {
	case string:
		return mailtext.Clean(t)
	case []any:
		for i := range t {
			t[i] = cleanValue(t[i])
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[mailtext.Clean(k)] = cleanValue(val)
		}
		return out
	}
	return v
}
