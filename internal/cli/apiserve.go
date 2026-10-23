// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"log/slog"

	"github.com/promptgate-ai/promptgate/internal/apigw"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// mountAPIs serves the API Gateway on surfaces.api_gateway.mount. It
// reads apis from the live snapshot, so APIs added by a reload answer
// at once; the mount itself needs a restart.
func mountAPIs(srv *server.Server, snap *snapshot.Snapshot, log *slog.Logger, observe event.Observer, events *ops.Bus, tokens *oauth.Manager) (stop func()) {
	o := apigw.Options{Snapshot: srv.Current, Log: log, Observe: observe, Events: events, GuardLLM: guardLLM(srv.Pool())}
	if tokens != nil { // a nil *Manager in the interface would not be nil
		o.Tokens = tokens
	}
	gw := apigw.New(o)
	srv.Mount(snap.Config.Surfaces.APIGateway.Mount, gw)
	if snap.Config.APIsOn() && snap.Keys.Len() == 0 {
		log.Warn("the API Gateway only accepts pg_ keys and none exists — create one with: promptgate keys create <name>")
	}
	return gw.Close
}
