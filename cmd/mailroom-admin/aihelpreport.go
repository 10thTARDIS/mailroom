// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"mailroom/internal/assist"
	"mailroom/internal/config"
	"mailroom/internal/egress"
	"mailroom/internal/store"
)

// `mailroom-admin ai-help-report [--ask]` says what AI help (ADR-068) is set up to do:
// each language model, whether it counts as an outside company's, whether Mailroom may
// connect to it, and how many people use it. READ-ONLY.
//
// --ask sends each model one fixed sentence, which has nothing to do with any mail, and
// says how it answered. Nobody's consent or limit is involved.
func runAIHelpReport(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ai-help-report", flag.ContinueOnError)
	ask := fs.Bool("ask", false, "send each language model one fixed sentence, with no mail in it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer d.close()
	models, err := config.LoadAIProviders(d.cfg.AIProvidersFile)
	if err != nil {
		return err
	}
	fmt.Printf("AI help\n  language models (%s): %d\n  tokens for each person in 24 hours (%s): %d\n",
		config.EnvAIProvidersFile, len(models), config.EnvAIDailyTokens, d.cfg.AIDailyTokens)
	if len(models) == 0 || d.cfg.AIDailyTokens == 0 {
		fmt.Println("  AI help is off: nothing about it is shown to anyone.")
	}

	users, err := d.store.ListActiveUserIDs(ctx)
	if err != nil {
		return fmt.Errorf("ai-help-report: list users: %w", err)
	}
	on := map[string]int{}
	off, gone := 0, 0
	var used int64
	for _, u := range users {
		if err := d.store.UserTx(ctx, u, func(tx *store.UserTx) error {
			c, err := tx.AIConsent(ctx)
			if err != nil {
				return err
			}
			if c == nil {
				off++
			} else {
				on[c.Provider]++
			}
			n, err := tx.AIUsed(ctx)
			used += n
			return err
		}); err != nil {
			return fmt.Errorf("ai-help-report: %w", err)
		}
	}
	for _, m := range models {
		printAIModel(ctx, os.Stdout, m, on[m.Name], net.DefaultResolver)
		delete(on, m.Name)
		if *ask {
			printAIAnswer(ctx, os.Stdout, assist.ProviderFor(m), m.Timeout())
		}
	}
	for _, n := range on {
		gone += n
	}
	fmt.Printf("\nPeople\n  AI help off                            %d\n  chose a model that is not set up now   %d\n  tokens used in the last 24 hours       %d\n",
		off, gone, used)
	return nil
}

func printAIModel(ctx context.Context, w io.Writer, m config.AIProvider, people int, r egress.Resolver) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	p("\n%s\n  host %s, model %s\n", m.Name, m.Host, m.Model)
	if m.Local {
		p("  declared local: people are told that it is on your network. If it passes questions on\n  to a company, take \"local\" out of its settings.\n")
	} else {
		p("  an outside company's: each person has to agree to this host and model first\n")
	}
	key := "none"
	if m.APIKey != "" {
		key = "read from its file"
	}
	p("  key: %s\n", key)
	addrs, err := aiAddresses(ctx, m, r)
	switch {
	case err != nil:
		p("  ⚠ its host could not be resolved: %v\n", err)
	default:
		if bad := assist.Blocked(m, addrs); bad != nil {
			p("  ⚠ Mailroom will not connect to it: %v\n", bad)
		} else {
			p("  its address is one Mailroom may connect to\n")
		}
	}
	p("  people who chose it: %d\n", people)
}

func aiAddresses(ctx context.Context, m config.AIProvider, r egress.Resolver) ([]netip.Addr, error) {
	u, err := url.Parse(m.URL)
	if err != nil {
		return nil, err
	}
	if a, err := netip.ParseAddr(u.Hostname()); err == nil {
		return []netip.Addr{a}, nil
	}
	return r.LookupNetIP(ctx, "ip", u.Hostname())
}

func printAIAnswer(ctx context.Context, w io.Writer, m assist.Provider, timeout time.Duration) {
	p := func(format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	var first time.Duration
	a, err := m.Ask(ctx, assist.Prompt{
		System: "Answer in one short sentence.", User: "Which day comes after Monday?", MaxTokens: 100,
	}, func(string) {
		if first == 0 {
			first = time.Since(start)
		}
	})
	if err != nil {
		p("  ⚠ asked a test question: %v\n", err)
		return
	}
	verdict := "and the answer is right"
	if !strings.Contains(strings.ToLower(a.Text), "tuesday") {
		verdict = "⚠ and the answer is wrong: it did not say Tuesday"
	}
	p("  asked a test question: it began to answer after %s and took %s, %s\n",
		first.Round(10*time.Millisecond), time.Since(start).Round(10*time.Millisecond), verdict)
	if a.Tokens == nil {
		p("  it does not say how many tokens it used, so each question counts as the most it could use\n")
	}
}
