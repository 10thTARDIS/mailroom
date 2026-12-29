// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"strings"
	"testing"

	"mailroom/internal/search"
)

// Every text condition reaches the search engine, so the limit is for all of them.
func TestSearchLengthCountsEveryCondition(t *testing.T) {
	long, half := strings.Repeat("a ", search.MaxQueryBytes/2+1), strings.Repeat("a", search.MaxQueryBytes/2+1)
	for name, f := range map[string]searchFilter{
		"query": {Query: long}, "text": {Text: long}, "subject": {Subject: long}, "body": {Body: long},
		"from": {From: long}, "to": {To: long}, "cc": {Cc: long}, "together": {Text: half, Query: half},
	} {
		if f.validate() == nil {
			t.Errorf("%s: no limit", name)
		}
	}
	if err := (searchFilter{Text: "garden", Query: "fence"}).validate(); err != nil {
		t.Errorf("an ordinary search is refused: %v", err)
	}
}
