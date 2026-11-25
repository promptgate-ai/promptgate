// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package webhook

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// TestType is the event a test delivery carries. It is not in the
// catalogue: only `promptgate webhooks test` sends it, to one webhook,
// whatever its events.
const TestType = "webhook.test"

// TestResult is what one test delivery found.
type TestResult struct {
	EventID  string
	Status   int
	Error    string // empty when the receiver answered 2xx
	Response string // its answer, cut at 2 KB
	Took     time.Duration
}

// Test signs and posts one webhook.test event to the webhook now, the
// way deliveries go — SSRF check, timeout, headers — without the queue.
func Test(ctx context.Context, cfg *config.Config, name string) (TestResult, error) {
	hook, ok := cfg.Webhooks[name]
	if !ok {
		return TestResult{}, fmt.Errorf("no webhook %q", name)
	}
	key, err := hook.SigningKey()
	if err != nil {
		return TestResult{}, err
	}
	e := ops.Event{Type: TestType, ID: ops.NewID(), Time: time.Now().UTC(),
		Data: map[string]any{"webhook": name, "message": "test delivery from promptgate webhooks test"}}
	body, err := json.Marshal(e)
	if err != nil {
		return TestResult{}, err
	}
	o := attempt(ctx, newClient(cfg.Security.SSRF, hook.Private), hook, key,
		store.Delivery{EventID: e.ID, EventType: e.Type, Payload: body}, time.Now())
	return TestResult{EventID: e.ID, Status: o.status, Error: o.err, Response: o.response, Took: o.took}, nil
}
