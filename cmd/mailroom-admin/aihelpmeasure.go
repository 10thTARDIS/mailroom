// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"mailroom/internal/assist"
	aieval "mailroom/internal/assist/evaluate"
	"mailroom/internal/config"
)

// `mailroom-admin ai-help-measure [--model NAME] [--feature F] [--parallel N] [--all]`
// asks a language model several hundred questions about invented mail and says how often
// each kind of answer was right (internal/assist/evaluate). It opens no database, reads
// no mail and stores nothing. With an outside company's model it costs what the
// questions cost there.
func runAIHelpMeasure(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ai-help-measure", flag.ContinueOnError)
	name := fs.String("model", "", "the name of the language model in the settings file; not needed when there is only one")
	file := fs.String("file", os.Getenv(config.EnvAIProvidersFile), "the settings file with the language models")
	feature := fs.String("feature", "", "only this one: "+strings.Join(aieval.Features, ", "))
	parallel := fs.Int("parallel", 2, "how many questions to ask at the same time")
	only := fs.String("only", "", "tuning or held-out: one part of the questions; the prompts were written while looking at the first")
	all := fs.Bool("all", false, "print every answer, not only those with a mistake")
	if err := fs.Parse(args); err != nil {
		return err
	}
	models, err := config.LoadAIProviders(*file)
	if err != nil {
		return err
	}
	m, err := pickAIModel(models, *name)
	if err != nil {
		return err
	}
	if *feature != "" && !slices.Contains(aieval.Features, *feature) {
		return fmt.Errorf("ai-help-measure: no feature %q; choose from %s", *feature, strings.Join(aieval.Features, ", "))
	}
	if *only != "" && *only != "tuning" && *only != "held-out" {
		return fmt.Errorf("ai-help-measure: --only is tuning or held-out, not %q", *only)
	}
	return measureAI(ctx, os.Stdout, os.Stderr, m, *feature, *only, *parallel, *all)
}

func pickAIModel(models []config.AIProvider, name string) (config.AIProvider, error) {
	var names []string
	for _, m := range models {
		if m.Name == name || name == "" && len(models) == 1 {
			return m, nil
		}
		names = append(names, m.Name)
	}
	if len(models) == 0 {
		return config.AIProvider{}, errors.New("ai-help-measure: no language model is set up; see the page \"AI help\"")
	}
	return config.AIProvider{}, fmt.Errorf("ai-help-measure: name one with --model: %s", strings.Join(names, ", "))
}

// timed gives each question the time people's questions get, and no longer answer than
// theirs may have.
type timed struct {
	m    config.AIProvider
	next assist.Provider
}

func (t timed) Ask(ctx context.Context, p assist.Prompt, onText func(string)) (assist.Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, t.m.Timeout())
	defer cancel()
	p.MaxTokens = min(p.MaxTokens, t.m.MaxAnswerTokens)
	return t.next.Ask(ctx, p, onText)
}

func measureAI(ctx context.Context, w, progress io.Writer, m config.AIProvider, feature, only string, parallel int, all bool) error {
	cases := slices.DeleteFunc(aieval.Corpus(), func(c aieval.Case) bool {
		return feature != "" && c.Feature != feature || only == "tuning" && c.HeldOut || only == "held-out" && !c.HeldOut
	})
	_, _ = fmt.Fprintf(w, "%s (%s)\ninvented mail %s, %d questions\n", m.Name, m.Model, aieval.Digest(), len(cases))
	done, failed := 0, 0
	outcomes := aieval.Run(ctx, timed{m, assist.ProviderFor(m)}, cases, parallel, func(o aieval.Outcome) {
		done++
		if o.Err != nil {
			failed++
		}
		if done%20 == 0 {
			_, _ = fmt.Fprintf(progress, "%d of %d answered\n", done, len(cases))
		}
	})
	if err := ctx.Err(); err != nil {
		return err
	}
	aieval.Write(w, outcomes, all)
	_, _ = fmt.Fprint(w, "\n\"At least\" is the lower end of the 95% interval. A scenario is asked with several names, dates\nand amounts, and those succeed or fail together, so look at the last column too.\n")
	if failed == len(outcomes) {
		return fmt.Errorf("ai-help-measure: no question was answered: %w", outcomes[0].Err)
	}
	return nil
}
