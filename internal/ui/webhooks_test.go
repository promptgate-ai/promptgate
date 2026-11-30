// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// TestWebhooksPage: the webhooks with their state, the deliveries, one
// delivery with its event, a test, and redelivering what failed —
// through the control tools, audited as ui:<user>.
func TestWebhooksPage(t *testing.T) {
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "ok")
	}))
	defer receiver.Close()
	h := newHarness(t, "")
	cfg := config.Default()
	cfg.Webhooks = map[string]config.Webhook{"ops": {URL: receiver.URL + "/hook?token=hidden", Secret: strings.Repeat("s", 32),
		Events: []string{"*"}, Private: true, Timeout: config.DefaultWebhookTimeout}}
	h.setConfig(cfg)
	h.u.opts.Control = control.New(control.Options{Snapshot: func() *snapshot.Snapshot { return h.snap }, LogPath: h.db,
		Audit: h.trail.Record})
	st, err := store.OpenWebhooks(h.db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, id := range []string{"evt_a", "evt_b"} {
		if _, err := st.Enqueue(ctx, "ops", id, "budget.exceeded", []byte(`{"type":"budget.exceeded","data":{"scope":"total"}}`), h.now, 100); err != nil {
			t.Fatal(err)
		}
	}
	ds, _ := st.Deliveries(ctx, store.DeliveryFilter{})
	failed := ds[0]
	failed.State, failed.Attempts, failed.DoneAt, failed.LastStatus, failed.LastError = store.DeliveryFailed, 10, h.now, 503, "HTTP 503"
	_ = st.Finish(ctx, failed)
	st.Close()

	c := h.signIn("admin", testPassword)
	res, body := h.do("GET", "/webhooks", c, nil)
	for _, want := range []string{">ops<", "budget.exceeded", "HTTP 503", "Redeliver failed", "Send test", "/webhooks/deliveries/"} {
		if res.StatusCode != 200 || !strings.Contains(body, want) {
			t.Errorf("list: %d, no %q", res.StatusCode, want)
		}
	}
	if strings.Contains(body, "token=hidden") || !strings.Contains(body, receiver.URL+"/hook<") {
		t.Error("the URL's token is shown")
	}
	if _, body := h.do("GET", "/webhooks?state=failed", c, nil); strings.Count(body, `href="/webhooks/deliveries/`) != 1 {
		t.Errorf("filter: %s", body)
	}
	if res, body := h.do("GET", "/webhooks/deliveries/1", c, nil); res.StatusCode != 200 || !strings.Contains(body, "&#34;scope&#34;: &#34;total&#34;") {
		t.Errorf("delivery: %d", res.StatusCode)
	}
	if res, _ := h.do("GET", "/webhooks/deliveries/99", c, nil); res.StatusCode != 404 {
		t.Errorf("missing delivery: %d", res.StatusCode)
	}

	if res, _ := h.do("POST", "/webhooks/ops/redeliver", c, url.Values{}); res.StatusCode != http.StatusForbidden {
		t.Errorf("without CSRF: %d", res.StatusCode)
	}
	res, _ = h.do("POST", "/webhooks/ops/test", c, url.Values{"csrf": {h.csrf(c)}})
	if loc := res.Header.Get("Location"); res.StatusCode != http.StatusSeeOther || !strings.Contains(loc, "tested=") ||
		!strings.Contains(loc, "HTTP+200") {
		t.Errorf("test: %d %s", res.StatusCode, loc)
	}
	res, _ = h.do("POST", "/webhooks/ops/redeliver", c, url.Values{"csrf": {h.csrf(c)}})
	if loc := res.Header.Get("Location"); !strings.HasSuffix(loc, "done=redelivered") {
		t.Errorf("redeliver: %s", loc)
	}
	if e := h.audited(1)[0]; e.Actor != "ui:admin" || e.Action != "webhook.redelivered" || e.Detail != "1 failed deliveries of ops" {
		t.Errorf("audit: %+v", e)
	}
	res, _ = h.do("POST", "/webhooks/delivery/redeliver", c, url.Values{"csrf": {h.csrf(c)}, "id": {"2"}})
	if loc := res.Header.Get("Location"); !strings.HasSuffix(loc, "done=none") { // still pending: nothing to queue
		t.Errorf("redeliver a pending one: %s", loc)
	}
}
