// SPDX-License-Identifier: AGPL-3.0-only

// Command search-relevance measures search on the synthetic corpus in
// internal/search/relevance and prints recall@10 and nDCG@10 for each class of
// query. It reads no mail and needs no database.
//
// It is a developer's tool, not part of mailroom-admin: the admin command is
// built without CGO, so it would measure the in-memory engine and print numbers
// that say nothing about the search Mailroom ships.
//
//	CGO_ENABLED=1 go run -tags tantivy ./cmd/search-relevance
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"mailroom/internal/search"
	"mailroom/internal/search/relevance"
	"mailroom/internal/search/tantivy"
)

func main() {
	memory := flag.Bool("memory", false, "measure the in-memory test engine instead of the shipped one")
	flag.Parse()
	if err := run(context.Background(), *memory); err != nil {
		fmt.Fprintln(os.Stderr, "search-relevance:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, memory bool) error {
	engine, open := "tantivy (shipped)", search.BackendFactory(tantivy.Open)
	switch {
	case memory:
		engine, open = "memory (tests only, not what Mailroom ships)", search.MemoryFactory
	case !tantivy.Available():
		return fmt.Errorf("this build has no Tantivy engine; build with CGO_ENABLED=1 -tags tantivy, or pass -memory to measure the test engine")
	}
	dir, err := os.MkdirTemp("", "search-relevance-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	c := relevance.NewCorpus()
	x, err := relevance.NewIndex(ctx, dir, open, c)
	if err != nil {
		return err
	}
	defer func() { _ = x.Close() }()

	fmt.Printf("engine  %s\ncorpus  %s (%d messages, %d queries)\n", engine, c.Digest()[:12], len(c.Messages), len(c.Queries))
	full := relevance.Remember(x.FullText())
	baseline, err := relevance.Evaluate(ctx, c, full)
	if err != nil {
		return err
	}
	strict, err := relevance.Evaluate(ctx, c, x.Strict())
	if err != nil {
		return err
	}
	for _, r := range []struct {
		name string
		res  relevance.Result
	}{{"full text, as the search box runs it", baseline}, {"full text without typo tolerance", strict}} {
		fmt.Printf("\n%s\n  %-6s %7s %8s %6s  %-22s %s\n", r.name, "class", "queries", "subjects", "empty", "recall@10", "nDCG@10")
		for _, class := range relevance.Classes {
			v := r.res.Classes[class]
			fmt.Printf("  %-6s %7d %8d %6d  %-22s %s\n", class, v.Queries, v.Clusters, v.Empty, v.Recall, v.NDCG)
		}
		fmt.Println("  " + relevance.FindsByMeaning(r.res).String())
	}
	fmt.Println("\nBrackets are 95% bootstrap intervals over subjects. The first gate is expected to fail until there is semantic search.")
	return nil
}
