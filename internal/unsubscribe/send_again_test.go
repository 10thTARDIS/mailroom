// SPDX-License-Identifier: AGPL-3.0-only

package unsubscribe

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/http2"
)

// A hostile HTTP/2 server that tries to make the client send the POST again.
func TestSendOnceToAServerThatAsksAgain(t *testing.T) {
	base := httptest.NewUnstartedServer(nil)
	base.StartTLS()
	cert := base.TLS.Certificates
	base.Close()
	for _, mode := range []string{"rst-refused-after-body", "goaway0-after-body", "rst-refused-on-headers", "goaway0-on-headers", "close-after-preface", "close-after-headers", "h1-close-after-request", "h1-408"} {
		var conns, headers, h1reqs int32
		protos := []string{"h2"}
		if mode[:2] == "h1" {
			protos = []string{"http/1.1"}
		}
		ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: cert, NextProtos: protos})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				atomic.AddInt32(&conns, 1)
				go func(c net.Conn) {
					defer func() { _ = c.Close() }()
					if mode[:2] == "h1" {
						buf := make([]byte, 4096)
						_ = c.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
						n, _ := c.Read(buf)
						if n > 0 {
							atomic.AddInt32(&h1reqs, 1)
						}
						if mode == "h1-408" {
							_, _ = c.Write([]byte("HTTP/1.1 408 Request Timeout\r\nConnection: close\r\nRetry-After: 0\r\nContent-Length: 0\r\n\r\n"))
						}
						return
					}
					pre := make([]byte, len(http2.ClientPreface))
					if _, err := io.ReadFull(c, pre); err != nil {
						return
					}
					if mode == "close-after-preface" {
						return
					}
					fr := http2.NewFramer(c, c)
					_ = fr.WriteSettings()
					for {
						f, err := fr.ReadFrame()
						if err != nil {
							return
						}
						switch f := f.(type) {
						case *http2.SettingsFrame:
							if !f.IsAck() {
								_ = fr.WriteSettingsAck()
							}
						case *http2.HeadersFrame:
							atomic.AddInt32(&headers, 1)
							switch mode {
							case "rst-refused-on-headers":
								_ = fr.WriteRSTStream(f.StreamID, http2.ErrCodeRefusedStream)
							case "goaway0-on-headers":
								_ = fr.WriteGoAway(0, http2.ErrCodeNo, nil)
								time.Sleep(50 * time.Millisecond)
								return
							case "close-after-headers":
								return
							}
						case *http2.DataFrame:
							if f.StreamEnded() {
								switch mode {
								case "rst-refused-after-body":
									_ = fr.WriteRSTStream(f.StreamID, http2.ErrCodeRefusedStream)
								case "goaway0-after-body":
									_ = fr.WriteGoAway(0, http2.ErrCodeNo, nil)
									time.Sleep(50 * time.Millisecond)
									return
								}
							}
						}
					}
				}(c)
			}
		}()
		send(context.Background(), loopbackClient(), offerFor(t, "https://"+ln.Addr().String()+"/u/tok"), anyPort)
		time.Sleep(300 * time.Millisecond)
		if atomic.LoadInt32(&headers) > 1 || atomic.LoadInt32(&h1reqs) > 1 || atomic.LoadInt32(&conns) != 1 {
			t.Errorf("%s: %d connections, %d requests", mode, conns, headers+h1reqs)
		}
		_ = ln.Close()
	}
}
