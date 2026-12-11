// SPDX-License-Identifier: AGPL-3.0-only

package gmailprobe

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"mailroom/internal/sync"
)

// BulkSizes are the batch sizes Q9 measures, smallest first. A size larger
// than All Mail holds is skipped.
var BulkSizes = []int{10, 100, 500, 1000}

// q9Bulk measures ONE UID STORE over many messages (#Q9): for each size, a
// probe-only label goes onto the newest messages in All Mail in one command,
// is read back in one FETCH, comes off in one command, and is read back again.
//
// SAFETY. The only thing written to these messages is a label whose name starts
// with the probe's prefix, created by the probe and deleted by cleanup (a label
// DELETE takes it off every message, so even an interrupted run leaves nothing
// behind once cleanup runs). No flag, no other label, no move.
func (r *run) q9Bulk(ctx context.Context) error {
	f := r.rep.finding(9)
	f.State = StateFailed
	label := r.prefix + "-bulk"
	if !strings.HasPrefix(label, r.prefix) || r.prefix == "" {
		return fmt.Errorf("%w: refusing a bulk label without the probe's prefix", errStopped)
	}
	if err := r.createLabel(ctx, label); err != nil {
		f.evidence("CREATE %s: %s", label, reply(err))
		return nil
	}
	_, all, err := r.sess.LiveUIDs(ctx, r.allMail)
	if err != nil {
		f.evidence("UID SEARCH ALL in %s: %s", r.allMail, reply(err))
		return nil
	}
	sort.Slice(all, func(i, j int) bool { return all[i] > all[j] }) // newest first
	f.evidence("All Mail holds %d messages; each size uses the newest of them", len(all))
	measured := 0
	for _, n := range BulkSizes {
		if n > len(all) {
			f.evidence("size %d: skipped, All Mail holds fewer messages", n)
			continue
		}
		set := all[:n]
		ok, line := r.bulkOnce(ctx, label, set)
		f.evidence("%s", line)
		if !ok {
			f.answer("a batch of %d did not complete; larger sizes were not tried", n)
			break
		}
		measured++
	}
	if measured > 0 {
		f.State = StateAnswered
		f.answer("measured %d batch size(s); timings are in the evidence and the summary", measured)
	}
	f.bound("One account, one connection, one moment: Gmail publishes no per-command limits, and timings vary with load and distance.")
	f.bound("Messages in All Mail only; a label on a message in Trash is not measured (Gmail keeps none there).")
	return nil
}

// bulkOnce adds the label to set, reads it back, removes it and reads back,
// each as one command. It reports whether every step answered OK with the
// expected read-back, and one evidence line with the timings.
func (r *run) bulkOnce(ctx context.Context, label string, set []sync.UID) (bool, string) {
	n := len(set)
	key := fmt.Sprintf("gmail_probe.bulk.%d.", n)
	// The same guard as every mutator in write.go: only a probe label.
	if !r.ownsLabel(label) {
		return false, fmt.Sprintf("size %d: refused, %q is not a probe label", n, label)
	}
	t := time.Now()
	echoes, err := r.sess.StoreGmailLabelsSet(ctx, r.allMail, 0, set, true, []string{label})
	add := time.Since(t)
	if err != nil {
		r.rep.sum(key+"add", "error: "+reply(err))
		return false, fmt.Sprintf("size %d: STORE +X-GM-LABELS answered %s after %s", n, reply(err), ms(add))
	}
	t = time.Now()
	got, err := r.sess.FetchGmailLabelsSet(ctx, r.allMail, 0, set)
	readAdd := time.Since(t)
	if err != nil {
		r.rep.sum(key+"read_after_add", "error: "+reply(err))
		return false, fmt.Sprintf("size %d: STORE ok in %s; FETCH answered %s", n, ms(add), reply(err))
	}
	carrying := countCarrying(got, label)
	t = time.Now()
	_, err = r.sess.StoreGmailLabelsSet(ctx, r.allMail, 0, set, false, []string{label})
	del := time.Since(t)
	if err != nil {
		r.rep.sum(key+"remove", "error: "+reply(err))
		return false, fmt.Sprintf("size %d: add %s (%d echoed, %d carrying); STORE -X-GM-LABELS answered %s", n, ms(add), len(echoes), carrying, reply(err))
	}
	t = time.Now()
	after, err := r.sess.FetchGmailLabelsSet(ctx, r.allMail, 0, set)
	readDel := time.Since(t)
	if err != nil {
		return false, fmt.Sprintf("size %d: FETCH after the remove answered %s", n, reply(err))
	}
	still := countCarrying(after, label)
	r.rep.sum(key+"add_ms", fmt.Sprint(add.Milliseconds()))
	r.rep.sum(key+"echoed", fmt.Sprint(len(echoes)))
	r.rep.sum(key+"read_ms", fmt.Sprint(readAdd.Milliseconds()))
	r.rep.sum(key+"carrying_after_add", fmt.Sprint(carrying))
	r.rep.sum(key+"remove_ms", fmt.Sprint(del.Milliseconds()))
	r.rep.sum(key+"carrying_after_remove", fmt.Sprint(still))
	line := fmt.Sprintf("size %d: add %s (%d echoed), read-back %s (%d of %d carrying), remove %s, read-back %s (%d still carrying)",
		n, ms(add), len(echoes), ms(readAdd), carrying, n, ms(del), ms(readDel), still)
	return carrying == n && still == 0, line
}

func countCarrying(got map[sync.UID][]string, label string) int {
	c := 0
	for _, ls := range got {
		for _, l := range ls {
			if strings.EqualFold(l, label) {
				c++
				break
			}
		}
	}
	return c
}

func ms(d time.Duration) string { return fmt.Sprintf("%d ms", d.Milliseconds()) }
