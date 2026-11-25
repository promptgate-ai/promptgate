// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/webhook"
)

const hookSecret = "test-secret-of-at-least-24-bytes"

// receiver records deliveries; /bad answers 410 Gone until healed.
type receiver struct {
	mu     sync.Mutex
	got    []http.Header
	bodies []string
	healed atomic.Bool
}

func (rc *receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	rc.mu.Lock()
	rc.got, rc.bodies = append(rc.got, r.Header.Clone()), append(rc.bodies, string(body))
	rc.mu.Unlock()
	if strings.HasSuffix(r.URL.Path, "/bad") && !rc.healed.Load() {
		w.WriteHeader(http.StatusGone)
		_, _ = io.WriteString(w, "receiver retired")
		return
	}
	_, _ = io.WriteString(w, "thanks")
}

func TestWebhookTools(t *testing.T) {
	rc := &receiver{}
	recv := httptest.NewServer(rc)
	defer recv.Close()
	mock := httptest.NewServer(mockllm.New(mockllm.DefaultOptions()))
	defer mock.Close()
	h := newHarness(t, nil)
	cfg := filepath.Join(h.home, "pg.yaml")
	_ = os.WriteFile(cfg, []byte(`server: {listen: 127.0.0.1:0}
providers:
  openai: {base_url: `+mock.URL+`/v1}
webhooks:
  ok: { url: "`+recv.URL+`/ok", secret: `+hookSecret+`, events: ["key.*"], private: true }
  bad: { url: "`+recv.URL+`/bad", secret: `+hookSecret+`, events: ["key.*"], private: true }
`), 0o600)
	g := runGateway(t, h, cfg, "--metrics", "127.0.0.1:0")
	defer g.stop()
	// Commands run beside the gateway with their own App on the same
	// directories, as a second promptgate process would.
	cli := newHarness(t, nil)
	cli.app.Paths = h.app.Paths
	run := func(args ...string) (int, string) {
		code := cli.run(append([]string{"--config", cfg}, args...)...)
		return code, cli.out.String() + cli.err.String()
	}
	hooks := func() map[string]webhookRow {
		_, out := run("webhooks", "list", "--json")
		var rows []webhookRow
		_ = json.Unmarshal([]byte(out), &rows)
		m := map[string]webhookRow{}
		for _, r := range rows {
			m[r.Name] = r
		}
		return m
	}

	if code, out := run("keys", "create", "alice"); code != 0 {
		t.Fatal(out)
	}
	// ok gets it; bad answers 410 and gives up at once.
	waitFor(t, func() bool { h := hooks(); return h["ok"].Delivered24h == 1 && h["bad"].Failed24h == 1 })
	if hk := hooks(); hk["ok"].State != "ok" || hk["ok"].URL != recv.URL+"/ok" || hk["bad"].Pending != 0 {
		t.Errorf("list: %+v", hk)
	}

	_, out := run("webhooks", "deliveries", "bad", "--state", "failed", "--json")
	var ds []deliveryJSON
	if err := json.Unmarshal([]byte(out), &ds); err != nil || len(ds) != 1 || ds[0].EventType != "key.created" || ds[0].Response != "receiver retired" {
		t.Fatalf("deliveries: %v %s", err, out)
	}
	if code, out := run("webhooks", "deliveries", "--id", strconv.FormatInt(ds[0].ID, 10)); code != 0 ||
		!strings.Contains(out, `"type": "key.created"`) || !strings.Contains(out, "answer:\nreceiver retired") {
		t.Errorf("--id:\n%s", out)
	}

	// test sends a signed webhook.test, whatever the webhook's events.
	if code, out := run("webhooks", "test", "ok"); code != 0 || !strings.Contains(out, "ok: delivered in") || !strings.Contains(out, "answer: thanks") {
		t.Errorf("test ok: %d %s", code, out)
	}
	rc.mu.Lock()
	last, lastBody := rc.got[len(rc.got)-1], rc.bodies[len(rc.bodies)-1]
	rc.mu.Unlock()
	key, _ := config.Webhook{Secret: hookSecret}.SigningKey()
	ts, _ := strconv.ParseInt(last.Get("webhook-timestamp"), 10, 64)
	if !strings.Contains(lastBody, `"type":"webhook.test"`) ||
		last.Get("webhook-signature") != webhook.Sign(key, last.Get("webhook-id"), time.Unix(ts, 0), []byte(lastBody)) {
		t.Errorf("test delivery: %v %s", last, lastBody)
	}
	if code, out := run("webhooks", "test", "bad"); code != 1 || !strings.Contains(out, "answered 410") {
		t.Errorf("test bad: %d %s", code, out)
	}
	if code, out := run("webhooks", "test", "nope"); code != 1 || !strings.Contains(out, `no webhook "nope"`) {
		t.Errorf("test unknown: %d %s", code, out)
	}

	// The receiver is back: redeliver what bad gave up. The next event
	// wakes the dispatcher; the redelivered one goes out first.
	rc.healed.Store(true)
	if code, out := run("webhooks", "redeliver", "--failed", "bad"); code != 0 || !strings.Contains(out, "Queued 1 deliveries again") {
		t.Fatalf("redeliver: %d %s", code, out)
	}
	run("keys", "create", "bob")
	waitFor(t, func() bool { return hooks()["bad"].Delivered24h == 2 })
	if code, out := run("audit", "list"); code != 0 || !strings.Contains(out, "webhook.redelivered") {
		t.Errorf("audit: %s", out)
	}
	if code, out := run("webhooks", "redeliver"); code == 0 || !strings.Contains(out, "--failed") {
		t.Errorf("redeliver without ids: %d %s", code, out)
	}

	m := metricsRe.FindStringSubmatch(g.out.String())
	if m == nil {
		t.Fatalf("no metrics URL:\n%s", g.out)
	}
	want := `promptgate_webhook_deliveries_total{webhook="bad",result="given_up"} 1`
	var body string
	waitFor(t, func() bool { _, body = scrape(t, m[1], ""); return strings.Contains(body, want) })
	for _, line := range []string{`promptgate_webhook_deliveries_total{webhook="ok",result="delivered"} 2`, `promptgate_webhook_pending{webhook="ok"} 0`} {
		if !strings.Contains(body, line) {
			t.Errorf("metrics lack %s", line)
		}
	}
}

func TestWebhooksWithoutLog(t *testing.T) {
	h := newHarness(t, nil)
	cfg := filepath.Join(h.home, "pg.yaml")
	_ = os.WriteFile(cfg, []byte("webhooks:\n  a: { url: \"https://example.com/h\", secret: "+hookSecret+", events: [\"*\"] }\n"), 0o600)
	if code := h.run("--config", cfg, "webhooks", "list"); code != 0 || !strings.Contains(h.out.String(), "idle") {
		t.Errorf("list before any delivery: %s %s", h.out, h.err)
	}
	if code := h.run("--config", cfg, "webhooks", "deliveries"); code != 0 || !strings.Contains(h.out.String(), "No deliveries yet") {
		t.Errorf("deliveries: %s %s", h.out, h.err)
	}
}
