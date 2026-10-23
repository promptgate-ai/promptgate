// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package console prints one line per request while `promptgate start`
// runs in a terminal. Printing happens on a background goroutine; the
// request path only enqueues, and drops the line when the queue is full,
// so a slow terminal can never slow the gateway down.
package console

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

const queueSize = 4096

// Printer renders request events to a writer.
type Printer struct {
	out     io.Writer
	color   bool
	cost    func(event.Event) (float64, bool)
	queue   chan event.Event
	dropped atomic.Int64
	done    chan struct{}
	once    sync.Once
}

// New starts a Printer; call Close to flush and stop it. cost may be nil.
func New(out io.Writer, color bool, cost func(event.Event) (float64, bool)) *Printer {
	if cost == nil {
		cost = func(event.Event) (float64, bool) { return 0, false }
	}
	p := &Printer{out: out, color: color, cost: cost, queue: make(chan event.Event, queueSize), done: make(chan struct{})}
	go p.loop()
	return p
}

// Observe enqueues an event without ever blocking.
func (p *Printer) Observe(e event.Event) {
	select {
	case p.queue <- e:
	default:
		p.dropped.Add(1)
	}
}

// Dropped returns how many lines were skipped because the queue was full.
func (p *Printer) Dropped() int64 { return p.dropped.Load() }

// Close prints what is queued and stops the background goroutine.
func (p *Printer) Close() {
	p.once.Do(func() { close(p.queue) })
	<-p.done
}

func (p *Printer) loop() {
	defer close(p.done)
	for e := range p.queue {
		_, _ = io.WriteString(p.out, p.format(e))
	}
	if n := p.dropped.Load(); n > 0 {
		fmt.Fprintf(p.out, "(%d request lines skipped — terminal too slow)\n", n)
	}
}

// format renders: time status provider model mode ttfb total size
// [tokens in→out] [cost] [key] [error]
func (p *Printer) format(e event.Event) string {
	var b strings.Builder
	b.Grow(160)
	b.WriteString(e.Time.Format("15:04:05"))
	b.WriteString("  ")
	b.WriteString(p.paint(statusColor(e.Status), fmt.Sprintf("%3d", e.Status)))
	fmt.Fprintf(&b, "  %-10s %-28s", e.Provider, truncate(e.Model, 28))
	mode := "     "
	switch {
	case e.Surface == event.SurfaceMCP:
		mode = "mcp  " // provider and model columns hold server and tool
	case e.Surface == event.SurfaceAPI:
		mode = "api  " // provider and model columns hold API and method
	case e.Stream:
		mode = "sse  "
	}
	b.WriteString(mode)
	fmt.Fprintf(&b, "ttfb %-8s total %-8s %-7s", dur(e.TTFB), dur(e.Duration), size(e.Bytes))
	if u := e.Usage(); u.Total() > 0 {
		fmt.Fprintf(&b, "  %d→%d tok", u.Input+u.CacheRead+u.CacheWrite, u.Output)
	}
	if usd, ok := p.cost(e); ok {
		fmt.Fprintf(&b, "  $%.6f", usd)
	}
	if e.Key != "" {
		b.WriteString("  key=" + e.Key)
	}
	if e.User != "" {
		b.WriteString("  user=" + e.User)
	}
	if g := e.Extras(); g.Endpoint != "" {
		b.WriteString("  endpoint=" + g.Endpoint)
		if g.Rule != "" {
			b.WriteString("  route=" + g.Rule)
		}
		if g.CacheHit {
			b.WriteString("  cache=hit")
		}
	}
	if e.Fallback != "" {
		b.WriteString("  " + p.paint("33", "after "+e.Fallback))
	}
	if e.Guard != "" {
		b.WriteString("  " + p.paint("35", e.Guard))
	}
	if e.Err != nil && e.Status >= 500 {
		b.WriteString("  " + p.paint("31", e.Err.Error()))
	}
	b.WriteByte('\n')
	return b.String()
}

func (p *Printer) paint(code, s string) string {
	if !p.color || code == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func statusColor(status int) string {
	switch {
	case status >= 500:
		return "31" // red
	case status >= 400:
		return "33" // yellow
	case status >= 200 && status < 300:
		return "32" // green
	default:
		return ""
	}
}

func dur(d time.Duration) string {
	switch {
	case d <= 0:
		return "-"
	case d < time.Millisecond:
		return fmt.Sprintf("%dµs", d.Microseconds())
	case d < time.Second:
		return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond))
	default:
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
}

func size(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	}
}

func truncate(s string, n int) string {
	if s == "" {
		return "-"
	}
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// IsTerminal reports whether f is an interactive terminal.
func IsTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
