// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"mailroom/internal/oauthserver"
)

// `mailroom-admin app-client-check <document URL>` (#288) checks what somebody who
// publishes a Mailroom app has to put on a website (docs/admin/app-publishing.md). It
// needs no database and no configuration, and it writes nothing.
func runAppClientCheck(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("app-client-check", flag.ContinueOnError)
	custom := fs.Bool("allow-custom-scheme", false, "the app may use a scheme of its own, as with MAILROOM_APP_CLIENTS_ALLOW_CUSTOM_SCHEME")
	private := fs.Bool("allow-private", false, "the website may be on a private address, as with MAILROOM_OAUTH_ALLOW_PRIVATE_CLIENT_HOSTS")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("app-client-check: give the address of one client metadata document")
	}
	return checkApp(ctx, os.Stdout, oauthserver.NewAppCheckClient(*private), fs.Arg(0), *custom)
}

func checkApp(ctx context.Context, w io.Writer, client oauthserver.Doer, entry string, custom bool) error {
	listed, err := oauthserver.ParseAppClients([]string{entry})
	if err != nil {
		return fmt.Errorf("app-client-check: %w", err)
	}
	if len(listed) != 1 {
		return errors.New("app-client-check: give the address of one client metadata document")
	}
	c := oauthserver.CheckApp(ctx, client, listed[0].ID, custom)
	// What a website says can hold characters that a terminal would obey.
	p := func(format string, a ...any) {
		_, _ = fmt.Fprintln(w, strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return -1
			}
			return r
		}, fmt.Sprintf(format, a...)))
	}
	p("%s", listed[0].ID)
	if c.Name != "" {
		p("  name: %s", c.Name)
	}
	bad := 0
	for _, f := range c.Findings {
		mark := "ok   "
		if !f.OK {
			mark = "WRONG"
			bad++
		}
		p("  %s  %s", mark, f.Text)
	}
	if want := listed[0].PinSHA256; c.Pin != "" && want != "" && want != c.Pin {
		p("  WRONG  the redirect addresses don't match the pin, so Mailroom refuses the app")
		bad++
	}
	if c.Pin != "" {
		p("\nTo list the app with these redirect addresses only:")
		p("  MAILROOM_APP_CLIENTS=%s#sha256=%s&dpop=required", listed[0].ID, c.Pin)
		p("\nThis can't be checked from here: the web server's log must not have the part after the ?.")
		p("Look for %s in it. It must not be there.", oauthserver.AppCheckCode)
	}
	if bad > 0 {
		return fmt.Errorf("app-client-check: %d thing(s) to fix", bad)
	}
	return nil
}
