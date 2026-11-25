// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/webhook"
)

// startWebhooks queues and delivers events to webhooks.* until stop,
// which runs after the gateways have drained: what they published is
// queued before it returns. The queue lives in the request log; without
// it there are no webhooks.
func startWebhooks(ctx context.Context, out *sinks, live func() *config.Config, log *slog.Logger) (*webhook.Dispatcher, func(), error) {
	if out.logPath == "" {
		if len(live().Webhooks) > 0 {
			log.Warn("webhooks need the request log for their delivery queue, and logging.store is off")
		}
		return nil, func() {}, nil
	}
	st, err := store.OpenWebhooks(out.logPath)
	if err != nil {
		return nil, nil, fmt.Errorf("webhooks: %w", err)
	}
	d := webhook.New(webhook.Options{Store: st, Config: live, Bus: out.events, Log: log})
	out.webhooks.Store(d)
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() { d.Run(runCtx); close(done) }()
	return d, func() { cancel(); <-done; _ = st.Close() }, nil
}
