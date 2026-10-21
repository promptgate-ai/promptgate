// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// countingConn counts how often the gateway touches a server.
type countingConn struct {
	caps        string
	fail        bool
	infos, call atomic.Int32
}

func (c *countingConn) Info(context.Context) (upstream.Info, error) {
	c.infos.Add(1)
	if c.fail {
		return upstream.Info{}, errors.New("down")
	}
	return upstream.Info{Era: mcp.EraLegacy, Capabilities: jsontext.Value(c.caps)}, nil
}

func (c *countingConn) Call(_ context.Context, _ string, _ jsontext.Value, _ upstream.CallOptions) (*mcp.Message, error) {
	c.call.Add(1)
	time.Sleep(20 * time.Millisecond) // let concurrent callers pile up
	return mustResult(mcp.IntID(1), `{"tools":[{"name":"a"}]}`), nil
}

func (c *countingConn) Close() error { return nil }

func (c *countingConn) State() upstream.State { return upstream.State{} }

func TestListsCacheWithoutTouchingTheServer(t *testing.T) {
	l := newLists()
	conn := &countingConn{caps: `{"tools":{}}`}
	srv := servers.Server{Name: "s", Conn: conn}
	done := make(chan struct{})
	for range 5 {
		go func() {
			if items, _, err := l.get(context.Background(), srv, servers.Tools, time.Minute); err != nil || len(items) != 1 {
				t.Errorf("get = %v %v", items, err)
			}
			done <- struct{}{}
		}()
	}
	for range 5 {
		<-done
	}
	l.get(context.Background(), srv, servers.Tools, time.Minute)
	if conn.infos.Load() != 1 || conn.call.Load() != 1 {
		t.Errorf("server touched %d/%d times, want once (a cached list must not start an idle program)", conn.infos.Load(), conn.call.Load())
	}
	// No capability: an empty list, cached, without a list call.
	bare := &countingConn{caps: `{}`}
	if items, _, err := l.get(context.Background(), servers.Server{Name: "b", Conn: bare}, servers.Prompts, time.Minute); err != nil || items != nil || bare.call.Load() != 0 {
		t.Errorf("no capability: %v %v %d", items, err, bare.call.Load())
	}
	// A failure is kept for a moment only.
	now := time.Now()
	l.now = func() time.Time { return now }
	down := &countingConn{fail: true}
	ds := servers.Server{Name: "d", Conn: down}
	l.get(context.Background(), ds, servers.Tools, time.Hour)
	l.get(context.Background(), ds, servers.Tools, time.Hour)
	now = now.Add(failedTTL + time.Second)
	if _, _, err := l.get(context.Background(), ds, servers.Tools, time.Hour); err == nil || down.infos.Load() != 2 {
		t.Errorf("failed list retried %d times, want 2 (%v)", down.infos.Load(), err)
	}
	l.prune([]servers.Server{srv})
	if len(l.m) != 1 {
		t.Errorf("prune kept %d entries", len(l.m))
	}
	// A caller that gives up gets its own error; the load goes on.
	slow := &countingConn{caps: `{"tools":{}}`}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := l.get(ctx, servers.Server{Name: "x", Conn: slow}, servers.Tools, time.Minute); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled caller: %v", err)
	}
}
