// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

// req is one agent request as the gateway handles it.
type req struct {
	key *auth.Key
	ip  netip.Addr // the agent's address, for ip_allowlist
	// cred, remote and forwarded let an endpoint tool call the model
	// pipeline as the agent did.
	cred, remote, forwarded string
	snap                    *snapshot.Snapshot
	era                     mcp.Era
	sess                    *session // legacy only
	notify                  func(*mcp.Message)
	// stream sends a message of PromptGate's own on the response's SSE
	// stream; nil when the agent accepts none.
	stream func(*mcp.Message) bool
	// trace is the POST's place in a trace; nil while telemetry is off.
	trace *tracectx.Context
}

// post handles one POST body: a message or a legacy batch.
func (g *Gateway) post(w http.ResponseWriter, r *http.Request, rq *req, body []byte) {
	msgs, batch, e := mcp.DecodeBatch(body)
	if e != nil {
		writeError(w, nil, e, mcp.HTTPStatus(e.Code))
		return
	}
	first := msgs[0]
	if id := r.Header.Get(mcp.HeaderSessionID); id != "" {
		if rq.sess = g.sessions.get(id, rq.key.Name); rq.sess == nil {
			writeError(w, first.ID, mcp.Errorf(mcp.CodeInvalidRequest, "Session not found"), http.StatusNotFound)
			return
		}
		rq.era = mcp.EraLegacy
		if v := r.Header.Get(mcp.HeaderProtocolVersion); v != "" && !mcp.Supported(v) {
			writeError(w, first.ID, mcp.UnsupportedVersion(v, mcp.LegacyVersions()), http.StatusBadRequest)
			return
		}
		if batch && !mcp.AllowsBatch(rq.sess.version) {
			writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "invalid request: batches are only allowed in protocol version %s", mcp.Version20250326), http.StatusBadRequest)
			return
		}
	} else {
		if batch {
			writeError(w, nil, mcp.Errorf(mcp.CodeInvalidRequest, "invalid request: batches need a %s session", mcp.Version20250326), http.StatusBadRequest)
			return
		}
		if first.Kind() == mcp.KindRequest && first.Method == mcp.MethodInitialize {
			g.initialize(w, rq, first)
			return
		}
		if e := g.classify(r, rq, first); e != nil {
			writeError(w, first.ID, e, mcp.HTTPStatus(e.Code))
			return
		}
	}
	var requests []*mcp.Message
	for _, m := range msgs {
		switch m.Kind() {
		case mcp.KindRequest:
			requests = append(requests, m)
		case mcp.KindNotification:
			g.notified(rq, m)
		case mcp.KindResult, mcp.KindError:
			// The answer to one of PromptGate's own requests (an approval).
			if rq.sess != nil {
				rq.sess.deliver(m)
			}
		}
	}
	switch {
	case len(requests) == 0:
		w.WriteHeader(http.StatusAccepted)
	case batch:
		out := make([]*mcp.Message, len(requests))
		var wg sync.WaitGroup
		for i, m := range requests {
			wg.Go(func() { out[i] = g.handle(r.Context(), rq, m) })
		}
		wg.Wait()
		b, _ := json.Marshal(out)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	default:
		g.respond(w, r, rq, requests[0])
	}
}

// classify reads the era of a request without a session: modern when
// _meta names a version, which must then agree with the headers.
// Legacy requests need the session initialize opened.
func (g *Gateway) classify(r *http.Request, rq *req, m *mcp.Message) *mcp.Error {
	rm, e := mcp.ReadMeta(m.Params)
	if e != nil {
		return e
	}
	if rm.Era() == mcp.EraModern {
		if e := rm.CheckModern(); e != nil {
			return e
		}
		if e := mcp.CheckHeaders(r.Header, m, rm.ProtocolVersion); e != nil {
			return e
		}
		rq.era = mcp.EraModern
		return nil
	}
	rq.era = mcp.EraLegacy
	if m.Kind() == mcp.KindRequest && m.Method != mcp.MethodPing {
		return mcp.Errorf(mcp.CodeInvalidRequest, "Bad Request: send initialize first, then the %s it returns — or %s in _meta (protocol %s)",
			mcp.HeaderSessionID, mcp.MetaProtocolVersion, mcp.LatestModern)
	}
	return nil
}

// respond answers one request: as JSON, or as an SSE stream when the
// agent asked for progress and accepts one, so progress arrives live.
func (g *Gateway) respond(w http.ResponseWriter, r *http.Request, rq *req, m *mcp.Message) {
	out := &responder{w: w}
	if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		rq.stream = out.send
		if rm, _ := mcp.ReadMeta(m.Params); rm.ProgressToken != nil {
			out.sse = true
			rq.notify = out.notify
		}
	}
	resp := g.handle(r.Context(), rq, m)
	status := http.StatusOK
	if rq.era == mcp.EraModern && resp.Kind() == mcp.KindError {
		status = mcp.HTTPStatus(resp.Error.Code)
	}
	out.finish(resp, status)
}

// notified handles a notification from the agent. Only a legacy
// cancellation needs work: the agent names the request it gave up on.
func (g *Gateway) notified(rq *req, m *mcp.Message) {
	if m.Method != mcp.MethodCancelled || rq.sess == nil {
		return
	}
	var p struct {
		RequestID jsontext.Value `json:"requestId"`
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return
	}
	if k, ok := mcp.IDKey(p.RequestID); ok {
		rq.sess.cancel(k)
	}
}

// track makes a legacy request cancellable by notifications/cancelled.
func track(ctx context.Context, rq *req, m *mcp.Message) (context.Context, func()) {
	if rq.sess == nil {
		return ctx, func() {}
	}
	k, ok := mcp.IDKey(m.ID)
	if !ok {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	rq.sess.track(k, cancel)
	return ctx, func() { rq.sess.untrack(k); cancel() }
}
