// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package api

import (
	"fmt"
	"strings"
	"testing"

	"mailroom/internal/store"
)

func gmailFile(filters ...string) []byte {
	return []byte(`<?xml version='1.0' encoding='UTF-8'?><feed xmlns='http://www.w3.org/2005/Atom' xmlns:apps='http://schemas.google.com/apps/2006'><!-- ` +
		store.NewULID().String() + ` -->` + strings.Join(filters, "") + `</feed>`)
}

func gmailFilter(props ...string) string {
	out := "<entry><category term='filter'></category><title>Mail Filter</title><content></content>"
	for i := 0; i < len(props); i += 2 {
		out += fmt.Sprintf("<apps:property name='%s' value='%s'/>", props[i], props[i+1])
	}
	return out + "<apps:property name='sizeOperator' value='s_sl'/></entry>"
}

func TestRuleFile(t *testing.T) {
	h := newComposeHarness(t)
	a, b := seedTwo(t, h.super)
	ctx := t.Context()
	count := func(what, sql string, want int, args ...any) {
		t.Helper()
		var n int
		if err := h.super.QueryRow(ctx, sql, append([]any{a.UserID.String()}, args...)...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != want {
			t.Errorf("%s: %d, want %d", what, n, want)
		}
	}
	const named = `SELECT count(*) FROM app.rules WHERE user_id = $1 AND name LIKE 'Gmail: %' AND enabled`
	changed := func() (n int) {
		t.Helper()
		if err := h.super.QueryRow(ctx, `SELECT count(*) FROM app.change_log WHERE user_id = $1`, a.UserID.String()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	states := func(r map[string]any) string {
		var out []string
		for _, one := range r["rules"].([]any) {
			out = append(out, one.(map[string]any)["state"].(string))
		}
		return strings.Join(out, " ")
	}
	filters := []string{
		gmailFilter("from", "shop@corp.test", "label", "Shops/Orders", "shouldArchive", "true"),
		gmailFilter("from", "shop@corp.test", "label", "Second"),
		gmailFilter("subject", "invoice", "label", "Shops/Orders", "shouldMarkAsRead", "true"),
		gmailFilter("hasTheWord", "hello", "label", "Never made"),
	}
	upload := func() map[string]any {
		return map[string]any{"blobId": uploadAs(t, h.api, a.UserID, gmailFile(filters...))}
	}
	file := upload()

	before := changed()
	look := reportOf(t, call(t, h.api.ruleFilePreview, a.UserID, file))
	expect(t, "preview", look, map[string]any{"filters": 4, "newLabels": []string{"Shops/Orders", "Second"}})
	if got := states(look); got != "new new unfit" {
		t.Errorf("preview: %s", got)
	}
	count("rules after a preview", named, 0)
	if n := changed(); n != before {
		t.Errorf("a preview wrote %d changes", n-before)
	}

	// The import says what the preview said, and does it.
	did := reportOf(t, call(t, h.api.ruleFileImport, a.UserID, file))
	if fmt.Sprint(did) != fmt.Sprint(look) {
		t.Errorf("the preview said\n%v\nand the import did\n%v", look, did)
	}
	count("rules", named, 2)
	count("labels", `SELECT count(*) FROM app.labels WHERE user_id = $1 AND name IN ('Shops/Orders', 'Second')`, 2)
	count("the label nothing needs", `SELECT count(*) FROM app.labels WHERE user_id = $1 AND name = 'Never made'`, 0)
	count("rules whose label is one", `SELECT count(*) FROM app.rules r JOIN app.labels l ON l.user_id = r.user_id AND l.id::text = r.actions->0->>'label'
		WHERE r.user_id = $1 AND r.name LIKE 'Gmail: %'`, 2)
	count("rules without a change row", named+` AND NOT EXISTS (SELECT 1 FROM app.change_log c WHERE c.user_id = $1 AND c.object_id = app.rules.id)`, 0)
	if _, mErr := h.api.ruleFilePreview(ctx, a.UserID, mustJSON(t, file)); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("the upload is still there: %v", mErr)
	}

	// Again: no rule twice, and nothing to tell the clients.
	before = changed()
	again := reportOf(t, call(t, h.api.ruleFileImport, a.UserID, upload()))
	expect(t, "again", again, map[string]any{"newLabels": []string{}})
	if got := states(again); got != "same same unfit" {
		t.Errorf("again: %s", got)
	}
	count("rules after a second import", named, 2)
	if n := changed(); n != before {
		t.Errorf("a second import wrote %d changes", n-before)
	}

	// One that the user changed stays theirs.
	if _, err := h.super.Exec(ctx, `UPDATE app.rules SET actions = '[{"type":"flag"}]' WHERE user_id = $1 AND name = 'Gmail: subject invoice'`, a.UserID.String()); err != nil {
		t.Fatal(err)
	}
	if got := states(reportOf(t, call(t, h.api.ruleFileImport, a.UserID, upload()))); got != "same taken unfit" {
		t.Errorf("after a change: %s", got)
	}
	count("rules after that", named, 2)

	for want, raw := range map[string][]byte{"notFilters": []byte("hello " + store.NewULID().String()), "tooMany": gmailFile(strings.Repeat(gmailFilter("from", "a@corp.test"), 2001)),
		"tooLarge": append(gmailFile(), []byte(strings.Repeat(" ", 5<<20))...)} {
		res := call(t, h.api.ruleFileImport, a.UserID, map[string]any{"blobId": uploadAs(t, h.api, a.UserID, raw)})
		if res["status"] != "failed" || res["reason"] != want || res["report"] != nil {
			t.Errorf("%s: %v", want, res)
		}
	}
	mine := upload()
	if _, mErr := h.api.ruleFilePreview(ctx, b.UserID, mustJSON(t, mine)); mErr == nil || mErr.Type != errInvalidArguments {
		t.Errorf("another account's upload: %v", mErr)
	}
	for _, id := range []string{strings.Repeat("ab", 32), "x"} {
		if _, mErr := h.api.ruleFileImport(ctx, a.UserID, mustJSON(t, map[string]any{"blobId": id})); mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s: %v", id, mErr)
		}
	}
}

// probeRuleFile is for the isolation tests: A names B's upload, and then has the same
// file, whose rule and label B has already.
func probeRuleFile(method string) func(*testing.T, *rlsHarness, rlsUser, rlsUser) {
	return func(t *testing.T, h *rlsHarness, a, b rlsUser) {
		raw := gmailFile(gmailFilter("from", store.NewULID().String()+"@corp.test", "label", rlsSentinel+method))
		args := map[string]any{"blobId": uploadAs(t, h.api, b.UserID, raw)}
		res, mErr := invokeAs(t, h, method, a.UserID, args)
		if mErr == nil || mErr.Type != errInvalidArguments {
			t.Errorf("%s of B's file: %v, %+v", method, res, mErr)
		}
		state := func(u rlsUser) any {
			t.Helper()
			res, mErr := invokeAs(t, h, method, u.UserID, map[string]any{"blobId": uploadAs(t, h.api, u.UserID, raw)})
			if mErr != nil || res["status"] != "done" {
				t.Fatalf("CONTROL FAILED: a user can't read their own file (%v, %+v)", res, mErr)
			}
			return reportOf(t, res)["rules"].([]any)[0].(map[string]any)["state"]
		}
		if res, mErr := invokeAs(t, h, "RuleFile/import", b.UserID, args); mErr != nil || res["status"] != "done" {
			t.Fatalf("CONTROL FAILED: B's import: %v, %+v", res, mErr)
		}
		if got := state(b); got != "same" {
			t.Fatalf("CONTROL FAILED: B's rule is not seen: %v", got)
		}
		if got := state(a); got != "new" {
			t.Errorf("%s compared A's file with B's rules: %v", method, got)
		}
	}
}
