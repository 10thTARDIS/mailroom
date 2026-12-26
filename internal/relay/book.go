// SPDX-License-Identifier: AGPL-3.0-only

package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// THE BOOK: everything the relay stores (ADR-075 section 2). One entry for each phone and
// server: the endpoint's name, Apple's token, the server's key, and the day of the last
// message. The day and not the time, because a time would be a log of when someone gets
// mail.
//
// It is held in memory and kept in one file of changes, a JSON object a line, rewritten
// when it is mostly history. A few hundred bytes a phone need no database, and a relay
// that needs none is one that somebody can run on the smallest machine.

// Entry is one endpoint.
type Entry struct {
	Name    string `json:"name"`
	Token   string `json:"token"`
	Sandbox bool   `json:"sandbox,omitempty"`
	Key     string `json:"key"`
	// Day is the last day with a message, or the day it was made: days since 1970, UTC.
	Day int64 `json:"day"`
}

// change is one line of the file. Exactly one of its parts is set.
type change struct {
	Add  *Entry `json:"add,omitempty"`
	Used string `json:"used,omitempty"`
	Day  int64  `json:"day,omitempty"`
	Del  string `json:"del,omitempty"`
}

// Book is safe for concurrent use. One process at a time may have the file open.
type Book struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	size    int64 // the file's length after the last complete line
	lines   int
	entries map[string]*Entry
	byToken map[string]map[string]struct{}
	broken  error
}

// compactAbove is how many lines of history are left alone.
const compactAbove = 1000

var errBookInUse = errors.New("relay: another process has the data file open")

// OpenBook reads the file at path, making it when it is not there.
func OpenBook(path string) (*Book, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("relay: open data file: %w", err)
	}
	b := &Book{path: path, file: f, entries: map[string]*Entry{}, byToken: map[string]map[string]struct{}{}}
	if err := b.load(); err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := b.compact(); err != nil {
		_ = b.file.Close()
		return nil, err
	}
	return b, nil
}

func (b *Book) load() error {
	if err := syscall.Flock(int(b.file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errBookInUse
	}
	// The other process may have put a new file in this one's place in between, and then
	// this lock is on a file that is no longer the one.
	mine, err := b.file.Stat()
	if err != nil {
		return fmt.Errorf("relay: read data file: %w", err)
	}
	if now, err := os.Stat(b.path); err != nil || !os.SameFile(mine, now) {
		return errBookInUse
	}
	r := bufio.NewReader(b.file)
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			// A last line without its end was being written when the power went. Nobody
			// was told that it had been stored.
			return nil
		}
		if err != nil {
			return fmt.Errorf("relay: read data file: %w", err)
		}
		var c change
		if err := json.Unmarshal(line, &c); err != nil {
			// Not skipped: a damaged file would quietly lose phones.
			return fmt.Errorf("relay: data file line %d is damaged: %w", b.lines+1, err)
		}
		b.apply(c)
		b.lines++
		b.size += int64(len(line))
	}
}

func (b *Book) apply(c change) {
	switch {
	case c.Add != nil:
		b.entries[c.Add.Name] = c.Add
		names := b.byToken[c.Add.Token]
		if names == nil {
			names = map[string]struct{}{}
			b.byToken[c.Add.Token] = names
		}
		names[c.Add.Name] = struct{}{}
	case c.Used != "":
		if e := b.entries[c.Used]; e != nil {
			// A new value and not a change of the old one, which Get has handed out.
			next := *e
			next.Day = c.Day
			b.entries[c.Used] = &next
		}
	case c.Del != "":
		if e := b.entries[c.Del]; e != nil {
			delete(b.entries, c.Del)
			delete(b.byToken[e.Token], c.Del)
			if len(b.byToken[e.Token]) == 0 {
				delete(b.byToken, e.Token)
			}
		}
	}
}

// write stores the changes, and only then applies them. sync waits for the disk.
func (b *Book) write(sync bool, changes ...change) error {
	if b.broken != nil {
		return b.broken
	}
	var buf bytes.Buffer
	for _, c := range changes {
		line, err := json.Marshal(c)
		if err != nil {
			return err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	_, err := b.file.WriteAt(buf.Bytes(), b.size)
	if err == nil && sync {
		err = b.file.Sync()
	}
	if err != nil {
		// Half a line may be there. Without it gone, the next one would be glued to it.
		if terr := b.file.Truncate(b.size); terr != nil {
			b.broken = fmt.Errorf("relay: data file cannot be repaired: %w", terr)
		}
		return fmt.Errorf("relay: write data file: %w", err)
	}
	b.size += int64(buf.Len())
	b.lines += len(changes)
	for _, c := range changes {
		b.apply(c)
	}
	if b.lines > compactAbove && b.lines > 4*len(b.entries) {
		return b.compact()
	}
	return nil
}

// compact rewrites the file with what there is now. The new file takes the old one's
// place in one step, so a crash leaves one of the two and never half of either.
func (b *Book) compact() error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, e := range b.entries {
		if err := enc.Encode(change{Add: e}); err != nil {
			return err
		}
	}
	dir := filepath.Dir(b.path)
	tmp, err := os.CreateTemp(dir, ".relay-*")
	if err != nil {
		return fmt.Errorf("relay: rewrite data file: %w", err)
	}
	fail := func(err error) error {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("relay: rewrite data file: %w", err)
	}
	// Locked before it has the name, so there is no moment in which the file is free.
	if err := syscall.Flock(int(tmp.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := os.Rename(tmp.Name(), b.path); err != nil {
		return fail(err)
	}
	_ = b.file.Close()
	b.file, b.size, b.lines = tmp, int64(buf.Len()), len(b.entries)
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// Get returns the endpoint with this name.
func (b *Book) Get(name string) (Entry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[name]
	if e == nil {
		return Entry{}, false
	}
	return *e, true
}

// Len is how many endpoints there are.
func (b *Book) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.entries)
}

// Add stores e. When its phone then has more than perPhone endpoints, the ones longest
// without a message go.
func (b *Book) Add(e Entry, perPhone int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	changes := []change{{Add: &e}}
	gone := map[string]bool{}
	for len(b.byToken[e.Token])-len(gone) >= perPhone {
		var oldest *Entry
		for name := range b.byToken[e.Token] {
			x := b.entries[name]
			if !gone[name] && (oldest == nil || x.Day < oldest.Day || (x.Day == oldest.Day && x.Name < oldest.Name)) {
				oldest = x
			}
		}
		if oldest == nil {
			break
		}
		gone[oldest.Name] = true
		changes = append(changes, change{Del: oldest.Name})
	}
	return b.write(true, changes...)
}

// Used notes that the endpoint had a message on this day. It writes once a day, and does
// not wait for the disk: what a crash can lose is one day of ninety.
func (b *Book) Used(name string, day int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.entries[name]
	if e == nil || e.Day >= day {
		return nil
	}
	return b.write(false, change{Used: name, Day: day})
}

// Delete removes an endpoint and reports whether it was there.
func (b *Book) Delete(name string) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries[name] == nil {
		return false, nil
	}
	return true, b.write(true, change{Del: name})
}

// Sweep removes the endpoints whose last day is before day, and returns how many.
func (b *Book) Sweep(day int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var changes []change
	for name, e := range b.entries {
		if e.Day < day {
			changes = append(changes, change{Del: name})
		}
	}
	if len(changes) == 0 {
		return 0, nil
	}
	return len(changes), b.write(true, changes...)
}

// Close closes the file.
func (b *Book) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.broken = errors.New("relay: the data file is closed")
	return b.file.Close()
}
