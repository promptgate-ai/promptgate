// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package webhook

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/netguard"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Defaults for Options.
const (
	DefaultMaxPending = 10000               // per webhook, beyond which new events are dropped
	DefaultKeep       = 30 * 24 * time.Hour // finished deliveries kept for inspection
	parallel          = 8                   // webhooks delivered to at once
	queueSize         = 4096                // events waiting to be queued
)

// idle is the longest the dispatcher sleeps: deliveries queued again by
// `promptgate webhooks redeliver` in another process, config reloads
// and removed webhooks are noticed by then.
var idle = 5 * time.Second // variable so tests can shorten it

// Options configure a Dispatcher.
type Options struct {
	Store  *store.WebhookStore
	Config func() *config.Config // the live config
	Bus    *ops.Bus
	Log    *slog.Logger
	// MaxPending caps each webhook's queue; 0 = DefaultMaxPending.
	MaxPending int
	Now        func() time.Time
}

// Dispatcher queues events for the webhooks that want them and delivers
// them. Start it before traffic, stop it after.
type Dispatcher struct {
	o       Options
	sub     *ops.Subscription
	wake    chan struct{}
	mu      sync.Mutex
	clients map[bool]*http.Client // by private, for the current SSRF settings
	ssrf    *config.SSRF
	dropped map[string]uint64
	stats   map[string]*Stats // by webhook, since start
}

// New subscribes to the bus; Run delivers.
func New(o Options) *Dispatcher {
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	if o.MaxPending <= 0 {
		o.MaxPending = DefaultMaxPending
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	d := &Dispatcher{o: o, wake: make(chan struct{}, 1), clients: map[bool]*http.Client{}, dropped: map[string]uint64{},
		stats: map[string]*Stats{}}
	d.sub = o.Bus.Subscribe("webhooks", queueSize, func(typ string) bool {
		for _, h := range o.Config().Webhooks {
			if h.Wants(typ) {
				return true
			}
		}
		return false
	})
	return d
}

// Run queues and delivers until ctx ends; events published meanwhile
// are queued before it returns.
func (d *Dispatcher) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() { d.queue(ctx) })
	d.deliverLoop(ctx)
	wg.Wait()
}

// queue stores each event for every webhook that wants it.
func (d *Dispatcher) queue(ctx context.Context) {
	for {
		select {
		case e, ok := <-d.sub.Events():
			if !ok {
				return
			}
			d.enqueue(e)
		case <-ctx.Done():
			for { // what was published before the stop still gets queued
				select {
				case e, ok := <-d.sub.Events():
					if !ok {
						return
					}
					d.enqueue(e)
				default:
					return
				}
			}
		}
	}
}

func (d *Dispatcher) enqueue(e ops.Event) {
	body, err := json.Marshal(e)
	if err != nil {
		d.o.Log.Error("webhook: encoding an event failed", "type", e.Type, "err", err)
		return
	}
	hooks := d.o.Config().Webhooks
	for _, name := range sortedNames(hooks) {
		if !hooks[name].Wants(e.Type) {
			continue
		}
		queued, err := d.o.Store.Enqueue(context.Background(), name, e.ID, e.Type, body, d.o.Now(), d.o.MaxPending)
		switch {
		case err != nil:
			d.o.Log.Error("webhook: queueing an event failed", "webhook", name, "type", e.Type, "err", err)
		case !queued:
			d.mu.Lock()
			d.dropped[name]++
			d.stat(name).Dropped++
			n := d.dropped[name]
			d.mu.Unlock()
			if n == 1 || n%1000 == 0 {
				d.o.Log.Warn("webhook queue full — events for it are dropped until the receiver catches up",
					"webhook", name, "pending", d.o.MaxPending, "dropped", n)
			}
		}
	}
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Dropped reports per webhook how many events a full queue refused.
func (d *Dispatcher) Dropped() map[string]uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]uint64, len(d.dropped))
	for k, v := range d.dropped {
		out[k] = v
	}
	return out
}

// deliverLoop attempts what is due, then sleeps until the next delivery
// is due, a new event arrives, or idle has passed.
func (d *Dispatcher) deliverLoop(ctx context.Context) {
	housekeeping := time.Time{}
	for ctx.Err() == nil {
		if now := d.o.Now(); now.Sub(housekeeping) > time.Hour {
			d.housekeep(ctx, now)
			housekeeping = now
		}
		d.deliverDue(ctx)
		d.notePending(ctx)
		wait := idle
		if next, ok, err := d.o.Store.NextDue(ctx); err == nil && ok {
			wait = min(wait, max(next.Sub(d.o.Now()), 10*time.Millisecond))
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-d.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

// housekeep fails the queues of removed webhooks and prunes old
// deliveries.
func (d *Dispatcher) housekeep(ctx context.Context, now time.Time) {
	var live []string
	for name, h := range d.o.Config().Webhooks {
		if !h.Disabled {
			live = append(live, name)
		}
	}
	if n, err := d.o.Store.FailOrphans(ctx, live, now); err == nil && n > 0 {
		d.o.Log.Info("webhook deliveries given up: their webhook was removed or disabled", "deliveries", n)
	}
	if _, err := d.o.Store.PruneDeliveries(ctx, now.Add(-DefaultKeep)); err != nil && ctx.Err() == nil {
		d.o.Log.Error("webhook: pruning deliveries failed", "err", err)
	}
}

// deliverDue attempts each webhook's oldest due delivery, a few hooks
// at a time.
func (d *Dispatcher) deliverDue(ctx context.Context) {
	due, err := d.o.Store.Due(ctx, d.o.Now())
	if err != nil {
		if ctx.Err() == nil {
			d.o.Log.Error("webhook: reading the queue failed", "err", err)
		}
		return
	}
	cfg := d.o.Config()
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for _, del := range due {
		hook, ok := cfg.Webhooks[del.Hook]
		if !ok || hook.Disabled {
			continue // housekeeping gives it up
		}
		key, err := hook.SigningKey()
		if err != nil {
			continue // validated on load
		}
		client := d.client(cfg.Security.SSRF, hook.Private)
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			d.deliver(ctx, client, del.Hook, hook, key, del)
		})
	}
	wg.Wait()
}

func (d *Dispatcher) deliver(ctx context.Context, client *http.Client, name string, hook config.Webhook, key []byte, del store.Delivery) {
	o := attempt(ctx, client, hook, key, del, d.o.Now())
	if ctx.Err() != nil {
		return // stopping: the attempt doesn't count, it is repeated after the restart
	}
	next := settle(del, o, d.o.Now())
	if err := d.o.Store.Finish(context.Background(), next); err != nil {
		d.o.Log.Error("webhook: recording a delivery failed", "webhook", name, "err", err)
		return
	}
	d.count(name, next)
	if next.State == store.DeliveryFailed {
		d.o.Log.Warn("webhook delivery failed for good", "webhook", name, "event", del.EventType, "id", del.EventID,
			"attempts", next.Attempts, "last_error", next.LastError)
	}
}

// client returns the HTTP client for a webhook: through the SSRF check
// unless private, never following redirects. Clients are rebuilt when
// security.ssrf changes.
func (d *Dispatcher) client(ssrf config.SSRF, private bool) *http.Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ssrf == nil || !slices.Equal(d.ssrf.Allow, ssrf.Allow) {
		d.clients, d.ssrf = map[bool]*http.Client{}, &ssrf
	}
	if c := d.clients[private]; c != nil {
		return c
	}
	c := newClient(ssrf, private)
	d.clients[private] = c
	return c
}

// newClient goes through the SSRF check unless private and never
// follows redirects.
func newClient(ssrf config.SSRF, private bool) *http.Client {
	return &http.Client{Transport: netguard.Transport(ssrf.Guard(private)),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func sortedNames(m map[string]config.Webhook) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
