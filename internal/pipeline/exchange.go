// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"bytes"
	"errors"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/identity"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// exchange carries one request through the pipeline.
type exchange struct {
	w      http.ResponseWriter
	r      *http.Request
	rt     route
	snap   *snapshot.Snapshot
	start  time.Time
	ev     event.Event
	dec    auth.Decision
	body   []byte             // as received; rewritten per attempt
	fields [5]jsonsniff.Field // sniffKeys
	user   identity.User
	sel    selection       // the candidate being tried
	alias  *snapshot.Alias // the alias the client asked for, if any
	cands  []selection     // primary first, then fallbacks
	taken  []ratelimit.Key // rate tokens to refund if nothing is sent
	// unusable says why admit dropped fallbacks, for failure messages.
	unusable []string
	// canon is the decoded request, set on the first translated attempt.
	canon    *llm.Request
	canonErr error
	// vault holds what guardrails redacted; answers get it back.
	vault *guard.Vault
	// answers are the guards that read the model's answer; nil: none.
	answers *guard.AnswerCheck
	// ep is the AI Gateway endpoint the request is for, if any; capture
	// holds its answer while it is checked against the output_schema.
	ep      *endpoint.Endpoint
	vals    []string // the endpoint's variable values
	capture *capture
	sess    *sessionState // endpoint session, if any
	tee     *tee          // copy of the answer for the session or cache
	cached  string        // cache key the answer is stored under

	candBuf  [4]selection // backing arrays: no allocation for short chains
	takenBuf [3]ratelimit.Key
}

// rejection is a stage's early answer to the client.
type rejection struct {
	status int
	msg    string
	header map[string]string // e.g. Retry-After
}

func reject(status int, msg string) *rejection { return &rejection{status: status, msg: msg} }

// stage is one pipeline step; it returns nil to continue.
type stage func(h *Engine, x *exchange) *rejection

// authenticate classifies the caller's credential.
func authenticate(_ *Engine, x *exchange) *rejection {
	if c := callerOf(x.r.Context()); c != nil && c.Key != nil {
		x.dec = auth.Decision{Managed: c.Key}
		x.ev.Key = c.Key.Name
		return nil
	}
	dec, err := auth.Decide(x.snap.Config.Auth.Mode, auth.Credential(x.r.Header), x.snap.Keys)
	if err != nil {
		return reject(http.StatusUnauthorized, err.Error())
	}
	x.dec = dec
	if dec.Managed != nil {
		x.ev.Key = dec.Managed.Name
	}
	return nil
}

// sniffKeys are the top-level members read in one pass over the body:
// model and stream, then identity.BodyFields.
var sniffKeys = []string{"model", "stream", "safety_identifier", "user", "metadata"}

// readBody buffers the request body (sized from Content-Length) and
// sniffs sniffKeys without decoding the document.
func readBody(_ *Engine, x *exchange) *rejection {
	r, limit := x.r, x.snap.Config.Server.MaxBodyBytes
	if r.Body == nil || r.Method == http.MethodGet {
		return nil
	}
	if r.ContentLength > limit {
		return reject(http.StatusRequestEntityTooLarge, "request body too large")
	}
	size := r.ContentLength
	if size < 0 {
		size = 4 << 10
	}
	buf := bytes.NewBuffer(make([]byte, 0, size+1)) // +1: EOF without regrowth
	if _, err := buf.ReadFrom(http.MaxBytesReader(x.w, r.Body, limit)); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return reject(http.StatusRequestEntityTooLarge, "request body too large")
		}
		return reject(http.StatusBadRequest, "could not read request body")
	}
	x.body = buf.Bytes()
	if len(x.body) > 0 && jsonsniff.FindInto(x.body, x.fields[:], sniffKeys...) == nil {
		x.ev.Model, _ = x.fields[0].String(x.body)
		x.ev.Stream = x.fields[1].Bool(x.body)
	} else {
		x.fields = [5]jsonsniff.Field{} // not JSON: nothing was found
	}
	return nil
}

// resolve picks alias, provider and upstream model, and lists the
// alias's fallbacks as further candidates.
func resolve(_ *Engine, x *exchange) *rejection {
	sel, err := selectProvider(x.snap, x.rt.family, x.r.Header.Get(ProviderHeader), x.ev.Model, x.dec.PassKey)
	if err != nil {
		return reject(http.StatusBadRequest, err.Error())
	}
	x.sel = sel
	x.ev.Provider, x.ev.Preset, x.ev.Model = sel.provider.Name, sel.provider.Preset, sel.model
	x.cands, x.alias = append(x.cands[:0], sel), sel.alias
	if a := sel.alias; a != nil {
		for _, fb := range a.Fallbacks {
			x.cands = append(x.cands, selection{provider: fb.Provider, model: fb.Model, rewrite: true, alias: fb.Alias})
		}
	}
	return nil
}
