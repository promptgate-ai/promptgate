// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package webhook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/netguard"
	"github.com/promptgate-ai/promptgate/internal/store"
)

var testKey = []byte("a test signing key of 32 bytes!!")

func plainClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func TestAttemptSignsAndSends(t *testing.T) {
	var got *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, body = r, must(io.ReadAll(r.Body))
		w.WriteHeader(204)
	}))
	defer srv.Close()
	hook := config.Webhook{URL: srv.URL + "/hook", Headers: map[string]string{"X-Team": "ops"}, Timeout: config.DefaultWebhookTimeout}
	d := store.Delivery{EventID: "evt_1", Payload: []byte(`{"type":"budget.exceeded"}`)}
	now := time.Unix(1700000000, 0)
	o := attempt(context.Background(), plainClient(), hook, testKey, d, now)
	if !o.ok() || o.status != 204 {
		t.Fatalf("outcome %+v", o)
	}
	h := got.Header
	if h.Get("Webhook-Id") != "evt_1" || h.Get("Webhook-Timestamp") != strconv.FormatInt(now.Unix(), 10) ||
		h.Get("Webhook-Signature") != Sign(testKey, "evt_1", now, body) || h.Get("X-Team") != "ops" ||
		h.Get("Content-Type") != "application/json" || !strings.HasPrefix(h.Get("User-Agent"), "PromptGate-Webhooks/") ||
		string(body) != string(d.Payload) || got.Method != "POST" || got.URL.Path != "/hook" {
		t.Fatalf("request %v %s", h, body)
	}
}

func TestAttemptOutcomes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fail":
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "boom\x00\x1b[31m "+strings.Repeat("x", 4000))
		case "/gone":
			w.WriteHeader(410)
		case "/redirect":
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
		case "/slow":
			time.Sleep(300 * time.Millisecond)
		}
	}))
	defer srv.Close()
	run := func(path string, timeout time.Duration, c *http.Client) outcome {
		hook := config.Webhook{URL: srv.URL + path, Timeout: config.Duration(timeout)}
		return attempt(context.Background(), c, hook, testKey, store.Delivery{EventID: "e", Payload: []byte("{}")}, time.Now())
	}
	if o := run("/fail", time.Second, plainClient()); o.ok() || o.status != 500 || len(o.response) > keepResponse ||
		strings.ContainsAny(o.response, "\x00\x1b") || !strings.HasPrefix(o.response, "boom") || o.err != "answered 500 Internal Server Error" {
		t.Errorf("500: %+v", o.err)
	}
	if o := run("/gone", time.Second, plainClient()); !o.gone || o.ok() {
		t.Errorf("410: %+v", o)
	}
	if o := run("/redirect", time.Second, plainClient()); o.ok() || !strings.Contains(o.err, "not followed") {
		t.Errorf("redirect: %+v", o)
	}
	if o := run("/slow", 50*time.Millisecond, plainClient()); o.ok() || !strings.Contains(o.err, "no answer within") {
		t.Errorf("timeout: %+v", o)
	}
	g, _ := netguard.New(nil)
	guarded := &http.Client{Transport: netguard.Transport(g)}
	if o := run("/ok", time.Second, guarded); o.ok() || !strings.Contains(o.err, "private: true") {
		t.Errorf("SSRF: %+v", o)
	}
}

func TestSettle(t *testing.T) {
	now := time.Now()
	d := store.Delivery{State: store.DeliveryPending}
	d = settle(d, outcome{status: 500, err: "answered 500"}, now)
	if d.State != store.DeliveryPending || d.Attempts != 1 || d.NextAt.Sub(now) < 27*time.Second || d.NextAt.Sub(now) > 33*time.Second {
		t.Fatalf("first failure %+v", d)
	}
	total := d.NextAt.Sub(now)
	for d.State == store.DeliveryPending {
		before := d.NextAt
		d = settle(d, outcome{err: "refused"}, before)
		if d.State == store.DeliveryPending {
			total += d.NextAt.Sub(before)
		}
	}
	if d.Attempts != MaxAttempts || d.State != store.DeliveryFailed || total < 40*time.Hour || total > 52*time.Hour {
		t.Fatalf("gave up after %d attempts and %s: %+v", d.Attempts, total, d)
	}
	if d := settle(store.Delivery{}, outcome{status: 200}, now); d.State != store.DeliveryDelivered || !d.DoneAt.Equal(now) {
		t.Fatalf("success %+v", d)
	}
	if d := settle(store.Delivery{}, outcome{status: 410, gone: true}, now); d.State != store.DeliveryFailed || d.Attempts != 1 {
		t.Fatalf("gone %+v", d)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
