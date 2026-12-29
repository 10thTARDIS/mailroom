// SPDX-License-Identifier: AGPL-3.0-only

// Command mailroom-relay passes notifications from Mailroom servers to iPhones (ADR-075).
//
// It is run by whoever publishes the app, once for everyone who uses it, and not by the
// people who run a Mailroom server. It links none of the server's settings, database or
// keys, and has no use for them.
//
//	mailroom-relay                # serve
//	mailroom-relay -healthcheck   # ask the running one, exit 0 if it answers
//	mailroom-relay -version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mailroom/internal/relay"
)

// version is stamped at build time (-ldflags "-X main.version=...").
var version = "0.0.0-dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	healthcheck := flag.Bool("healthcheck", false, "ask the running relay, exit 0 if it answers")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if err := run(*healthcheck); err != nil {
		fmt.Fprintf(os.Stderr, "mailroom-relay: %v\n", err)
		os.Exit(1)
	}
}

func run(healthcheck bool) error {
	s, err := relay.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	if healthcheck {
		return ask(s.Listen)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	book, err := relay.OpenBook(s.Data)
	if err != nil {
		return err
	}
	defer func() { _ = book.Close() }()

	r := relay.New(relay.Config{Origin: s.Origin, Book: book, Apple: s.Apple, Limits: s.Limits, TrustedProxies: s.Trusted, Log: log})
	if s.Apple == nil {
		log.Warn("Apple's key is not set: the relay runs and sends nothing")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go r.Run(ctx)

	srv := &http.Server{
		Addr:              s.Listen,
		Handler:           r.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		// Its lines can name the address of a caller.
		ErrorLog: slog.NewLogLogger(slog.DiscardHandler, slog.LevelError),
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	log.Info("relay is running", "version", version, "listen", s.Listen, "endpoints", book.Len())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	end, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(end); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func ask(listen string) error {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the relay answered %d", resp.StatusCode)
	}
	return nil
}
