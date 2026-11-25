// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package lists

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/ops"
)

// MaxBytes caps a fetched list.
const MaxBytes = 16 << 20

// retryAfter is the wait after a failed fetch, unless refresh is shorter.
var retryAfter = time.Minute // variable so tests can shorten it

// Fetcher keeps the copies of URL lists in Local.Dir current: each URL
// is fetched when it has no copy or its copy is older than refresh,
// then every refresh. A failure keeps the last good copy.
type Fetcher struct {
	Local    Local
	Client   *http.Client                          // nil: 30 s timeout, redirects on the same host only
	OnChange func()                                // a copy changed after Prime: reload
	Publish  func(typ string, data map[string]any) // may be nil
	Log      *slog.Logger                          // may be nil

	mu      sync.Mutex
	pollers map[string]*poller // by Source.key()
	wg      sync.WaitGroup
}

type poller struct {
	src    Source
	cancel context.CancelFunc
}

// Prime fetches the URLs that have no copy yet, all at once, so the
// first load has their entries. Only failures of required sources are
// returned; the others start empty and are retried by Sync.
func (f *Fetcher) Prime(ctx context.Context, sources []Source) error {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	for _, s := range unique(sources) {
		if _, ok := f.Local.Status(s); ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.fetch(ctx, s); err != nil && s.Required {
				mu.Lock()
				errs = append(errs, err)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Sync polls exactly the URL sources given, until ctx ends: new ones
// start, removed ones stop, one whose refresh changed restarts.
func (f *Fetcher) Sync(ctx context.Context, sources []Source) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pollers == nil {
		f.pollers = map[string]*poller{}
	}
	want := map[string]Source{}
	for _, s := range unique(sources) {
		want[s.key()] = s
	}
	for k, p := range f.pollers {
		if s, ok := want[k]; !ok || s.Refresh != p.src.Refresh {
			p.cancel()
			delete(f.pollers, k)
		}
	}
	for k, s := range want {
		if _, ok := f.pollers[k]; ok {
			continue
		}
		pctx, cancel := context.WithCancel(ctx)
		f.pollers[k] = &poller{src: s, cancel: cancel}
		f.wg.Add(1)
		go func() { defer f.wg.Done(); f.poll(pctx, s) }()
	}
}

// Wait returns once every poller has stopped (their ctx ended).
func (f *Fetcher) Wait() { f.wg.Wait() }

func (f *Fetcher) poll(ctx context.Context, s Source) {
	refresh := time.Duration(s.Refresh)
	wait := time.Duration(0)
	if m, ok := f.Local.Status(s); ok && m.Error == "" {
		wait = max(0, refresh-time.Since(m.Checked))
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		changed, err := f.fetch(ctx, s)
		if ctx.Err() != nil {
			return
		}
		next := refresh
		if err != nil {
			next = min(refresh, retryAfter)
		} else if changed && f.OnChange != nil {
			f.OnChange()
		}
		t.Reset(next)
	}
}

// fetch updates the copy of s; changed reports new entries.
func (f *Fetcher) fetch(ctx context.Context, s Source) (changed bool, err error) {
	m, have := f.Local.Status(s)
	m.URL = s.Name()
	failedBefore := m.Error != ""
	defer func() {
		if err != nil {
			m.Error, m.Failed = err.Error(), time.Now()
			if !failedBefore { // once per run of failures
				f.publish(ops.ListFailed, map[string]any{"list": s.Name(), "error": err.Error(), "copy": have})
			}
			f.logf(slog.LevelWarn, "list fetch failed — keeping the last copy", "list", s.Name(), "err", err)
		}
		if werr := f.Local.writeMeta(s, m); werr != nil && err == nil {
			err = werr
		}
	}()
	body, notModified, validators, err := f.get(ctx, s, m, have)
	if err != nil {
		return false, fmt.Errorf("list %s: %w", s.Name(), err)
	}
	m.Checked, m.Error, m.Failed = time.Now(), "", time.Time{}
	if notModified {
		return false, nil
	}
	entries, err := s.Parse(body)
	if err != nil {
		return false, fmt.Errorf("list %s: %w", s.Name(), err)
	}
	// The validators are kept only with a copy they describe, so a list
	// that didn't parse is asked for in full again.
	m.ETag, m.LastModified = validators.Get("ETag"), validators.Get("Last-Modified")
	if old, rerr := os.ReadFile(f.Local.body(s)); rerr == nil && bytes.Equal(old, body) {
		return false, nil
	}
	if err := writeFile(f.Local.body(s), body); err != nil {
		return false, err
	}
	m.Fetched, m.Entries = m.Checked, len(entries)
	f.publish(ops.ListUpdated, map[string]any{"list": s.Name(), "entries": len(entries)})
	f.logf(slog.LevelInfo, "list updated", "list", s.Name(), "entries", len(entries))
	return true, nil
}

// Try fetches s without storing anything and returns its entries.
func (f *Fetcher) Try(ctx context.Context, s Source) (int, error) {
	body, _, _, err := f.get(ctx, s, Meta{}, false)
	if err != nil {
		return 0, fmt.Errorf("list %s: %w", s.Name(), err)
	}
	entries, err := s.Parse(body)
	if err != nil {
		return 0, fmt.Errorf("list %s: %w", s.Name(), err)
	}
	return len(entries), nil
}

func (f *Fetcher) get(ctx context.Context, s Source, m Meta, have bool) (body []byte, notModified bool, validators http.Header, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, false, nil, err
	}
	for k, v := range s.Headers {
		req.Header.Set(k, v)
	}
	if have {
		if m.ETag != "" {
			req.Header.Set("If-None-Match", m.ETag)
		}
		if m.LastModified != "" {
			req.Header.Set("If-Modified-Since", m.LastModified)
		}
	}
	c := f.Client
	if c == nil {
		c = &http.Client{Timeout: 30 * time.Second, CheckRedirect: sameHost}
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, false, nil, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotModified && have:
		return nil, true, nil, nil
	case res.StatusCode < 200 || res.StatusCode > 299:
		return nil, false, nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if err != nil {
		return nil, false, nil, err
	}
	if len(body) > MaxBytes {
		return nil, false, nil, fmt.Errorf("larger than %d MiB", MaxBytes>>20)
	}
	return body, false, res.Header, nil
}

// sameHost refuses redirects to another host: a list's headers often
// carry a token, and Go forwards headers other than Authorization and
// Cookie to wherever a redirect points.
func sameHost(req *http.Request, via []*http.Request) error {
	switch {
	case len(via) >= 10:
		return errors.New("stopped after 10 redirects")
	case req.URL.Host != via[0].URL.Host:
		return fmt.Errorf("redirect to another host (%s) refused", req.URL.Host)
	}
	return nil
}

func (f *Fetcher) publish(typ string, data map[string]any) {
	if f.Publish != nil {
		f.Publish(typ, data)
	}
}

func (f *Fetcher) logf(level slog.Level, msg string, args ...any) {
	if f.Log != nil {
		f.Log.Log(context.Background(), level, msg, args...)
	}
}

// unique drops URL sources that share a copy, and every file source.
func unique(sources []Source) []Source {
	seen := map[string]bool{}
	var out []Source
	for _, s := range sources {
		if s.URL == "" || seen[s.key()] {
			continue
		}
		seen[s.key()] = true
		out = append(out, s)
	}
	return out
}
