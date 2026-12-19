// SPDX-License-Identifier: AGPL-3.0-only

package senderwarn

// Lookalike reports the known domain that domain visually collides with: the
// same Skeleton, but not the same domain (#318, ADR-063's lookalikeKnown
// signal for links). ok is false for a domain that is itself known, one that
// collides with nothing, and a nil Index.
//
// It answers over exactly the set NewIndex was built from, so a change to what
// "known" means (#320) changes the sender warning and the link signal together,
// which ADR-063 asks for.
func (ix *Index) Lookalike(domain string) (known string, ok bool) {
	if ix == nil {
		return "", false
	}
	d := normalizeDomain(domain)
	if d == "" {
		return "", false
	}
	k, found := ix.bySkeleton[Skeleton(d)]
	if !found || k == "" || k == d {
		return "", false
	}
	return k, true
}
