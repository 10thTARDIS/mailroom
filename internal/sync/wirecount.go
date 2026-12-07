// SPDX-License-Identifier: AGPL-3.0-only

package sync

import (
	"net"
	"sync/atomic"
)

// WireCounter counts the bytes a session reads from its connection. It is for
// the Gmail probe (mailroom-admin gmail-probe), which must report how much it
// downloaded: Google's download limit cannot be measured safely, but what the
// probe itself pulled can be counted exactly. The count is of the bytes on the
// socket, so with TLS it includes TLS framing, and it includes protocol
// chatter as well as message data. That over-counts what a quota would charge,
// never under-counts it.
type WireCounter struct{ n atomic.Int64 }

// Bytes is the number of bytes read so far.
func (w *WireCounter) Bytes() int64 { return w.n.Load() }

// WithWireCounter returns a copy of c whose connection reports its reads to w.
func (c Config) WithWireCounter(w *WireCounter) Config {
	c.wire = w
	return c
}

// countingConn wraps the raw connection beneath TLS.
type countingConn struct {
	net.Conn
	w *WireCounter
}

func (c *countingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.w.n.Add(int64(n))
	}
	return n, err
}
