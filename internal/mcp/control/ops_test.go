// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// TestWebhookAndAuditTools: the webhooks and their deliveries, a test
// delivery, redelivering what failed, and the audit trail — read and
// changed through the control tools.
func TestWebhookAndAuditTools(t *testing.T) {
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, "thanks")
	}))
	defer receiver.Close()
	cfg := baseConfig + "webhooks:\n  ops:\n    url: " + receiver.URL + "/hook?token=hidden\n    secret: " + strings.Repeat("s", 32) +
		"\n    events: [\"*\"]\n    private: true\n"
	e := newEnv(t, cfg, logged("openai", "gpt-4.1", "inline", 200))
	st, err := store.OpenWebhooks(e.c.o.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, now := context.Background(), time.Now()
	for i := range 3 {
		if _, err := st.Enqueue(ctx, "ops", "evt_"+string(rune('a'+i)), "budget.exceeded", []byte(`{"type":"budget.exceeded"}`), now, 100); err != nil {
			t.Fatal(err)
		}
	}
	ds, _ := st.Deliveries(ctx, store.DeliveryFilter{Hook: "ops"})
	failed := ds[0]
	failed.State, failed.Attempts, failed.DoneAt, failed.LastStatus, failed.LastError = store.DeliveryFailed, 10, now, 500, "HTTP 500"
	if err := st.Finish(ctx, failed); err != nil {
		t.Fatal(err)
	}
	st.Close()

	if out, isErr := e.call("webhooks", `{}`); isErr || !strings.Contains(out, `"pending":2`) || strings.Contains(out, "hidden") {
		t.Errorf("webhooks: %s", out)
	}
	if out, _ := e.call("webhook_deliveries", `{"limit":2}`); !strings.Contains(out, `"next_before"`) || strings.Count(out, `"event_type"`) != 2 {
		t.Errorf("page: %s", out)
	}
	if out, _ := e.call("webhook_deliveries", `{"state":"failed"}`); !strings.Contains(out, `"last_error":"HTTP 500"`) || strings.Count(out, `"id"`) != 1 {
		t.Errorf("failed: %s", out)
	}
	if out, _ := e.call("webhook_deliveries", `{"id":1}`); !strings.Contains(out, `"payload":"{\"type\":\"budget.exceeded\"}"`) {
		t.Errorf("one: %s", out)
	}
	if out, isErr := e.call("webhook_deliveries", `{"id":99}`); !isErr || !strings.Contains(out, "no delivery 99") {
		t.Errorf("missing: %s", out)
	}
	if out, isErr := e.call("webhook_redeliver", `{"failed_of":"ops"}`); isErr || out != `{"queued":1}` {
		t.Errorf("redeliver: %s", out)
	}
	if out, isErr := e.call("webhook_redeliver", `{}`); !isErr || !strings.Contains(out, "ids or failed_of") {
		t.Errorf("redeliver without target: %s", out)
	}
	if out, isErr := e.call("webhook_test", `{"name":"ops"}`); isErr || !strings.Contains(out, `"delivered":true`) || !strings.Contains(out, `"response":"thanks"`) {
		t.Errorf("test: %s", out)
	}
	if out, isErr := e.call("webhook_test", `{"name":"nope"}`); !isErr || !strings.Contains(out, "no webhook") {
		t.Errorf("test unknown: %s", out)
	}
	e.mu.Lock()
	audited := len(e.audits) == 1 && e.audits[0].Action == "webhook.redelivered" && e.audits[0].Actor == "mcp:admin" &&
		e.audits[0].Detail == "1 failed deliveries of ops"
	e.mu.Unlock()
	if !audited {
		t.Errorf("audit entries: %+v", e.audits)
	}
	if out, isErr := e.call("audit", `{"since":"1h","action":"key.*"}`); isErr || !strings.Contains(out, `"entries":[]`) {
		t.Errorf("audit: %s", out)
	}
}
