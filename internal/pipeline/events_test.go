// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

func TestLimitEvent(t *testing.T) {
	bus := ops.New()
	sub := bus.Subscribe("test", 8, nil)
	f := newFixture(t, func(c *config.Config) {
		c.Limits.Keys = map[string]config.Limit{"team": slow(1)}
	}, WithEvents(bus))
	for range 4 {
		f.do("POST", "/v1/chat/completions", f.key, `{"model":"m"}`)
	}
	if len(sub.Events()) != 1 {
		t.Fatalf("%d events for 3 refusals within a minute, want 1", len(sub.Events()))
	}
	e := <-sub.Events()
	if e.Type != ops.LimitExceeded || e.Data["scope"] != "key" || e.Data["name"] != "team" {
		t.Fatalf("event %+v", e)
	}
}
