// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
)

// FailingAfter is how many requests in a row a provider must fail
// before provider.failing fires.
const FailingAfter = 5

// clientClosed is the status of a request the client abandoned (the
// pipeline's 499): it says nothing about the provider.
const clientClosed = 499

// throttleWindow paces the per-request runtime events.
const throttleWindow = time.Minute

// Watch returns a request observer that turns what requests show into
// events: guardrail blocks, and providers that keep failing and recover.
// Its fast path is a few field checks and atomic loads; nil without a
// bus.
func Watch(b *Bus) event.Observer {
	if b == nil {
		return nil
	}
	w := &watcher{bus: b}
	return w.observe
}

type watcher struct {
	bus       *Bus
	providers sync.Map // name → *providerState
}

type providerState struct {
	mu      sync.Mutex
	streak  atomic.Int32 // failures in a row
	failing atomic.Bool
	since   time.Time // when it started failing
	last    string    // the last failure, for the event
}

func (w *watcher) observe(e event.Event) {
	if e.Guard != "" {
		w.guard(e)
	}
	if e.Surface == event.SurfaceAI {
		w.provider(e)
	}
}

// guard publishes each blocking finding of the summary ("secrets:
// blocked aws_access_key; pii: masked email×2").
func (w *watcher) guard(e event.Event) {
	for part := range strings.SplitSeq(e.Guard, "; ") {
		name, rest, ok := strings.Cut(part, ": blocked ")
		if !ok {
			continue
		}
		kind, _, _ := strings.Cut(rest, " ")
		kind, _, _ = strings.Cut(kind, "×")
		data := map[string]any{"guard": name, "kind": kind, "key": e.Key, "surface": e.Surface.String(),
			"status": e.Status}
		switch e.Surface {
		case event.SurfaceMCP:
			data["server"], data["method"] = e.Provider, e.Route
		case event.SurfaceAPI:
			data["api"] = e.Provider
		default:
			data["route"] = e.Route
			if ep := e.Extras().Endpoint; ep != "" {
				data["endpoint"] = ep
			}
		}
		w.bus.Throttle(GuardrailBlocked+"\x00"+e.Key+"\x00"+name, throttleWindow, GuardrailBlocked, data)
	}
}

// provider counts failures per provider: attempts the fallback list
// names as failed (a 5xx status or unreachable), and the final answer.
// Rate limits (429) and local refusals don't count: the provider is up.
func (w *watcher) provider(e event.Event) {
	var failed []string
	if e.Fallback != "" {
		for part := range strings.SplitSeq(e.Fallback, ", ") {
			name, why, ok := cutLast(part)
			if ok && (why == "unreachable" || len(why) == 3 && why[0] == '5') {
				failed = appendOnce(failed, name, why)
			}
		}
	}
	if e.Provider != "" && e.Status != 0 {
		if e.Status >= 500 && e.Status != 501 {
			failed = appendOnce(failed, e.Provider, statusText(e.Status))
		} else if e.Status < 500 && e.Status != clientClosed && !named(failed, e.Provider) {
			w.ok(e.Provider, e.Time)
		}
	}
	for i := 0; i < len(failed); i += 2 {
		w.fail(failed[i], failed[i+1])
	}
}

func (w *watcher) state(name string) *providerState {
	if s, ok := w.providers.Load(name); ok {
		return s.(*providerState)
	}
	s, _ := w.providers.LoadOrStore(name, &providerState{})
	return s.(*providerState)
}

func (w *watcher) ok(name string, at time.Time) {
	s := w.state(name)
	if s.streak.Load() == 0 && !s.failing.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.streak.Store(0)
	if s.failing.CompareAndSwap(true, false) {
		w.bus.Publish(ProviderRecovered, map[string]any{"provider": name,
			"down_seconds": int(at.Sub(s.since).Seconds())})
	}
}

func (w *watcher) fail(name, why string) {
	s := w.state(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.streak.Add(1)
	s.last = why
	if n >= FailingAfter && s.failing.CompareAndSwap(false, true) {
		s.since = w.bus.now()
		w.bus.Publish(ProviderFailing, map[string]any{"provider": name, "failures": int(n), "last_error": why})
	}
}

// cutLast splits "anthropic 529" at its last space.
func cutLast(s string) (string, string, bool) {
	i := strings.LastIndexByte(s, ' ')
	if i <= 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func appendOnce(pairs []string, name, why string) []string {
	if named(pairs, name) {
		return pairs
	}
	return append(pairs, name, why)
}

func named(pairs []string, name string) bool {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i] == name {
			return true
		}
	}
	return false
}

func statusText(code int) string {
	b := [3]byte{byte('0' + code/100%10), byte('0' + code/10%10), byte('0' + code%10)}
	return string(b[:])
}
