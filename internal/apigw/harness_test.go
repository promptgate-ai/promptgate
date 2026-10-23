// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// seen is what the upstream received.
type seen struct {
	method, uri string
	header      http.Header
	body        string
}

type harness struct {
	t           *testing.T
	url         string // the gateway
	full, other string // keys: every API, only "other"
	up          *httptest.Server
	mu          sync.Mutex
	got         []seen
	answer      http.HandlerFunc // the upstream's answer; default 200 "ok"
	events      []event.Event
	gw          *Gateway
}

// logged returns the events observed so far.
func (h *harness) logged() []event.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]event.Event(nil), h.events...)
}

// setAnswer replaces the upstream's answer; requests still running may
// read it.
func (h *harness) setAnswer(fn http.HandlerFunc) {
	h.mu.Lock()
	h.answer = fn
	h.mu.Unlock()
}

func (h *harness) received() []seen {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]seen(nil), h.got...)
}

// api is a private API (the test upstream listens on loopback) with
// the defaults Load would fill in.
func api(u string) config.API {
	return config.API{URL: u, Private: true, Timeout: config.DefaultAPITimeout, Query: config.APIQueryKeep,
		MaxRequestBytes: config.DefaultAPIRequestBytes, MaxResponseBytes: config.DefaultAPIResponseBytes}
}

func newHarness(t *testing.T, mutate ...func(h *harness, c *config.Config)) *harness {
	t.Helper()
	h := &harness{t: t}
	h.up = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.got = append(h.got, seen{r.Method, r.RequestURI, r.Header.Clone(), string(b)})
		answer := h.answer
		h.mu.Unlock()
		if answer != nil {
			answer(w, r)
			return
		}
		w.Header().Set("Set-Cookie", "session=upstream")
		w.Header().Set("X-Upstream", "yes")
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(h.up.Close)
	cfg := config.Default()
	cfg.APIs = map[string]config.API{"echo": api(h.up.URL + "/base"), "other": api(h.up.URL)}
	for _, k := range []struct {
		name string
		apis []string
		dst  *string
	}{{"full", nil, &h.full}, {"narrow", []string{"other"}, &h.other}} {
		plain, hash, err := auth.Generate()
		if err != nil {
			t.Fatal(err)
		}
		*k.dst = plain
		cfg.Keys = append(cfg.Keys, config.Key{Name: k.name, Hash: hash, APIs: k.apis})
	}
	for _, m := range mutate {
		m(h, cfg)
	}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	gw := New(Options{Snapshot: func() *snapshot.Snapshot { return snap }, Observe: func(e event.Event) {
		h.mu.Lock()
		h.events = append(h.events, e)
		h.mu.Unlock()
	}})
	t.Cleanup(gw.Close)
	h.gw = gw
	mux := http.NewServeMux()
	mux.Handle(cfg.Surfaces.APIGateway.Mount+"/", gw)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

type reply struct {
	status int
	header http.Header
	body   string
	err    error // reading the answer
}

// do sends a request through the gateway; header pairs follow the body.
func (h *harness) do(method, path, key, body string, header ...string) reply {
	h.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, h.url+path, rd)
	if err != nil {
		h.t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Add(header[i], header[i+1])
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil { // the connection was cut before any answer
		return reply{err: err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return reply{resp.StatusCode, resp.Header, string(b), err}
}

// errType is the type of a PromptGate error answer.
func (r reply) errType() string {
	_, rest, ok := strings.Cut(r.body, `"type":"`)
	if !ok {
		return ""
	}
	typ, _, _ := strings.Cut(rest, `"`)
	return typ
}
