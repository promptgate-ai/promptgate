// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package console

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestFormat(t *testing.T) {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":120,"completion_tokens":30}}`))
	p := &Printer{cost: func(event.Event) (float64, bool) { return 0.00042, true }}
	now := time.Date(2026, 10, 16, 10, 42, 13, 0, time.UTC)
	line := p.format(event.Event{
		Time: now, Tap: tap, Provider: "openai", Model: "gpt-4o-mini", Stream: true, Status: 200, Key: "team", User: "alice", Extra: &event.Extra{Endpoint: "ticket"},
		TTFB: 270 * time.Microsecond, Duration: 1200 * time.Millisecond, Bytes: 4200, Fallback: "anthropic 529", Guard: "pii: masked email",
	})
	for _, want := range []string{"10:42:13", "200", "openai", "gpt-4o-mini", "sse", "ttfb 270µs", "total 1.20s", "4.1KB", "120→30 tok", "$0.000420", "key=team  user=alice  endpoint=ticket", "after anthropic 529", "pii: masked email"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q missing %q", line, want)
		}
	}
	if strings.Contains(line, "\x1b[") {
		t.Error("no colour codes without colour")
	}
	noCost := func(event.Event) (float64, bool) { return 0, false }
	errLine := (&Printer{color: true, cost: noCost}).format(event.Event{Time: now, Status: 502, Err: errors.New("upstream down"), Model: strings.Repeat("m", 40)})
	if strings.Contains(errLine, "tok") || strings.Contains(errLine, "$") {
		t.Errorf("no usage, no cost: %q", errLine)
	}
	if !strings.Contains(errLine, "\x1b[31m502") || !strings.Contains(errLine, "upstream down") || !strings.Contains(errLine, "…") {
		t.Errorf("error line = %q", errLine)
	}
	mcpLine := (&Printer{cost: noCost}).format(event.Event{Time: now, Status: 200, Provider: "github", Model: "get_issue",
		Key: "agent", Surface: event.SurfaceMCP, Stream: true})
	if !strings.Contains(mcpLine, "github     get_issue") || !strings.Contains(mcpLine, "mcp  ") || strings.Contains(mcpLine, "sse") {
		t.Errorf("mcp line = %q", mcpLine)
	}
}

func TestHelpers(t *testing.T) {
	durs := map[time.Duration]string{0: "-", 950 * time.Microsecond: "950µs", 12500 * time.Microsecond: "12.5ms", 3 * time.Second: "3.00s"}
	for d, want := range durs {
		if got := dur(d); got != want {
			t.Errorf("dur(%v) = %q, want %q", d, got, want)
		}
	}
	sizes := map[int64]string{12: "12B", 2048: "2.0KB", 3 << 20: "3.0MB"}
	for n, want := range sizes {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q, want %q", n, got, want)
		}
	}
	for status, want := range map[int]string{200: "32", 404: "33", 503: "31", 101: ""} {
		if statusColor(status) != want {
			t.Errorf("statusColor(%d)", status)
		}
	}
	if truncate("", 5) != "-" || truncate("abc", 5) != "abc" {
		t.Error("truncate")
	}
}

func TestPrinterQueuesAndFlushes(t *testing.T) {
	var buf bytes.Buffer
	p := New(&buf, false, nil)
	for i := 0; i < 3; i++ {
		p.Observe(event.Event{Status: 200, Provider: "openai"})
	}
	p.Close()
	p.Close() // idempotent
	if n := strings.Count(buf.String(), "\n"); n != 3 {
		t.Errorf("printed %d lines, want 3:\n%s", n, buf.String())
	}
}

// blockingWriter stalls until released, simulating a frozen terminal.
type blockingWriter struct{ release chan struct{} }

func (w blockingWriter) Write(p []byte) (int, error) { <-w.release; return len(p), nil }

func TestObserveNeverBlocks(t *testing.T) {
	w := blockingWriter{release: make(chan struct{})}
	p := New(w, false, nil)
	start := time.Now()
	for i := 0; i < queueSize+500; i++ {
		p.Observe(event.Event{Status: 200})
	}
	if time.Since(start) > time.Second {
		t.Fatal("Observe blocked on a stalled terminal")
	}
	if p.Dropped() == 0 {
		t.Error("overflow must be counted as dropped")
	}
	close(w.release)
	p.Close()
}

func TestIsTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f) {
		t.Error("a regular file is not a terminal")
	}
	f.Close()
	if IsTerminal(f) {
		t.Error("closed file is not a terminal")
	}
}
