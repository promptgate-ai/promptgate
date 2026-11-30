// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/anomaly"
	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/console"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/telemetry"
	"github.com/promptgate-ai/promptgate/internal/webhook"
)

// storeOff disables the request log.
const storeOff = "off"

// logPath resolves logging.store: "default" is promptgate.db in the OS
// data directory, relative paths are relative to it, "off" disables it.
func (a *App) logPath(cfg *config.Config) (string, error) {
	p := cfg.Logging.Store
	if p == storeOff {
		return "", nil
	}
	if filepath.IsAbs(p) {
		return p, nil
	}
	dir, err := a.Paths.DataDir()
	if err != nil {
		return "", err
	}
	if p == config.DefaultStore {
		p = "promptgate.db"
	}
	return filepath.Join(dir, p), nil
}

// sinks are the request observers of a running gateway.
type sinks struct {
	observe event.Observer
	budgets *budget.Tracker
	metrics *metrics.Collector // nil when metrics.listen is off
	live    bool               // request lines are printed
	logPath string             // empty when the request log is off
	closers []func()
	// versions records the endpoint versions of a snapshot in the log.
	versions func(*snapshot.Snapshot)
	// anomalies checks endpoints after every window; nil when off.
	anomalies *anomaly.Runner
	writer    *store.Writer
	// events carries operational events to webhooks and metrics.
	events *ops.Bus
	// webhooks is the running dispatcher, for metrics; nil without one.
	webhooks atomic.Pointer[webhook.Dispatcher]
	// sealer encrypts and opens request content in the log; nil
	// without a request log.
	sealer store.Sealer
	// telemetry exports spans, logs and metrics over OTLP; nil without
	// telemetry.otlp. Atomic: the metrics read its counters while it
	// starts.
	telemetry atomic.Pointer[telemetry.Sink]
}

// openAnomalies prepares the endpoint anomaly checks; start runs them.
func (s *sinks) openAnomalies(cfg *config.Config, path string, log *slog.Logger) error {
	r, err := store.OpenReader(path)
	if err != nil {
		return err
	}
	s.closers = append(s.closers, func() { _ = r.Close() })
	a := cfg.Anomalies
	s.anomalies = &anomaly.Runner{Reader: r, Writer: s.writer, Log: log, Events: s.events,
		Rules: anomaly.Rules{MinRequests: a.MinRequests, Sensitivity: a.Sensitivity, MinBaseline: anomaly.DefaultRules.MinBaseline}}
	return nil
}

// otlpCounts reports the telemetry exporter's counters to the metrics.
func (s *sinks) otlpCounts() map[string]metrics.OTLPCounts {
	if t := s.telemetry.Load(); t != nil {
		return t.Stats()
	}
	return nil
}

// webhookCounts reports the dispatcher's counters to the metrics.
func (s *sinks) webhookCounts() map[string]metrics.WebhookCounts {
	d := s.webhooks.Load()
	if d == nil {
		return nil
	}
	out := map[string]metrics.WebhookCounts{}
	for name, st := range d.Stats() {
		out[name] = metrics.WebhookCounts{Delivered: st.Delivered, Retried: st.Retried, GivenUp: st.GivenUp,
			Dropped: st.Dropped, Pending: st.Pending}
	}
	return out
}

// close flushes the sinks; call it after the server has drained.
func (s *sinks) close() {
	for i := len(s.closers) - 1; i >= 0; i-- {
		s.closers[i]()
	}
}

// openSinks wires the console printer and the request log. current is
// read lazily by the cost function, so price changes apply on reload.
func (a *App) openSinks(configPath string, cfg *config.Config, current func() *snapshot.Snapshot, log *slog.Logger) (*sinks, error) {
	s := &sinks{events: ops.New()}
	s.closers = append(s.closers, s.events.Close) // closed last, after every publisher
	cost := func(e event.Event) (float64, bool) { return costOf(current(), e) }
	var printer, writer event.Observer
	if live, color := a.consoleMode(cfg.Logging.Console); live {
		p := console.New(a.Out, color, cost)
		s.closers = append(s.closers, p.Close)
		printer, s.live = p.Observe, true
	}
	path, err := a.logPath(cfg)
	if err != nil {
		return nil, err
	}
	if path != "" {
		if s.sealer, err = a.logSealer(configPath); err != nil {
			return nil, err
		}
		loc, _ := cfg.Budgets.Location() // validated on load
		w, err := store.Open(path, store.Options{Retention: cfg.Logging.Retention.Std(),
			StatsRetention: cfg.Logging.StatsRetention.Std(), Location: loc, Cost: cost, Log: log, Events: s.events,
			Sealer: s.sealer})
		if err != nil {
			return nil, err
		}
		s.closers = append(s.closers, func() { _ = w.Close() })
		writer, s.logPath, s.writer = w.Observe, path, w
		s.versions = func(snap *snapshot.Snapshot) {
			if err := w.RecordVersions(endpointVersions(snap)); err != nil {
				log.Error("recording endpoint versions failed", "err", err)
			}
		}
	}
	if path != "" && cfg.Anomalies.On() {
		if err := s.openAnomalies(cfg, path, log); err != nil {
			s.close()
			return nil, err
		}
	}
	// Opened after the writer, whose migration creates the database the
	// tracker restores spend from; closed before it.
	if s.budgets, err = openBudgets(cfg, path, cost, log); err != nil {
		s.close()
		return nil, err
	}
	s.budgets.SetEvents(s.events)
	s.closers = append(s.closers, s.budgets.Close)
	var collect event.Observer
	// The collector also runs for OTLP metrics alone; start opens the
	// Prometheus port only with metrics.listen.
	if m := cfg.Metrics; m.Enabled() || cfg.Telemetry.MetricsOn() {
		mo := metrics.Options{Buckets: m.Buckets, MaxSeries: m.MaxSeries, UserLabel: m.UserLabel,
			Cost: cost, Budgets: s.budgets, Events: s.events.Stats, Webhooks: s.webhookCounts, OTLP: s.otlpCounts, Log: log}
		if s.anomalies != nil {
			mo.Anomalies = s.anomalies.Active
		}
		s.metrics = metrics.New(mo)
		s.closers = append(s.closers, s.metrics.Close)
		collect = s.metrics.Observe
	}
	var trace event.Observer
	if cfg.Telemetry.On() {
		o := telemetry.Options{Cost: cost, Log: log}
		if s.metrics != nil {
			o.Metrics = s.metrics.Snapshot
		}
		t := telemetry.New(cfg.Telemetry, o)
		s.telemetry.Store(t)
		// Closed before the collector: its last push reads the metrics.
		s.closers = append(s.closers, func() { t.Close(5 * time.Second) })
		trace = t.Observe
	}
	s.observe = event.Fanout(printer, writer, s.budgets.Observe, collect, trace, ops.Watch(s.events))
	return s, nil
}

// costOf prices an event with the provider-reported model first (often a
// dated snapshot), then the requested one.
func costOf(snap *snapshot.Snapshot, e event.Event) (float64, bool) {
	if e.Extras().CacheHit {
		return 0, true // answered from the endpoint cache: no provider call, nothing to pay
	}
	if snap == nil || e.Tap == nil {
		return 0, false
	}
	u := e.Usage()
	if u.Total() == 0 {
		return 0, false
	}
	for _, model := range []string{u.Model, e.Model} {
		if p, ok := snap.Pricing.Lookup(e.Preset, model); ok {
			return p.Cost(u), true
		}
	}
	return 0, false
}

// endpointVersions lists a snapshot's endpoints for the version history.
func endpointVersions(snap *snapshot.Snapshot) []store.Version {
	now := time.Now()
	var vs []store.Version
	for _, e := range snap.Endpoints.All() {
		cfg, _ := json.Marshal(e.Config)
		vs = append(vs, store.Version{Endpoint: e.Slug, Version: e.Version, FirstSeen: now, Config: cfg})
	}
	return vs
}
