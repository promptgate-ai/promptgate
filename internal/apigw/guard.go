// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/promptgate-ai/promptgate/internal/clientip"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/guard/restore"
)

// statusGuardBlocked answers a request a guardrail refused.
const statusGuardBlocked = http.StatusUnprocessableEntity

// guarded runs one call's guardrails. What the caller sends counts as
// content of role assistant (an agent wrote it, as MCP tool arguments),
// what the API answers as role tool — so a guard covers API calls
// exactly where it covers the same roles in model and MCP traffic.
type guarded struct {
	set   *guard.Set
	req   *guard.Request
	vault *guard.Vault // redacted request values, restored in the answer
}

// bodyKind says how a body is read for inspection.
type bodyKind uint8

const (
	bodyOpaque bodyKind = iota // binary, or a stream: passed as it is
	bodyJSON                   // every string value
	bodyText                   // the whole body as one text
)

// kindOf classifies a body by its Content-Type; one without a type is
// text when it is valid UTF-8.
func kindOf(h http.Header, body []byte) bodyKind {
	ct := h.Get("Content-Type")
	if ct == "" {
		if utf8.Valid(body) {
			return bodyText
		}
		return bodyOpaque
	}
	mt, _, err := mime.ParseMediaType(ct)
	switch {
	case err != nil:
		return bodyOpaque
	case mt == "application/json" || strings.HasSuffix(mt, "+json"):
		return bodyJSON
	case mt == "text/event-stream":
		return bodyOpaque
	case strings.HasPrefix(mt, "text/") || mt == "application/xml" || strings.HasSuffix(mt, "+xml") ||
		mt == "application/x-www-form-urlencoded" || mt == "application/x-ndjson" || mt == "application/graphql":
		return bodyText
	}
	return bodyOpaque
}

// inspectable reports whether an answer's body will be read: a typed
// text or JSON body that isn't compressed or streamed.
func inspectable(h http.Header) bool {
	return !compressed(h) && h.Get("Content-Type") != "" && kindOf(h, nil) != bodyOpaque
}

// guards returns the call's guardrails — global, guardrails.apis of the
// API, the key's — or nil when none apply.
func (g *Gateway) guards(r *http.Request, c *call) (*guarded, error) {
	set, err := c.snap.Guards.ForAPI(c.name, c.key.Name)
	if err != nil || set == nil {
		return nil, err
	}
	gr := &guard.Request{Key: c.key.Name, IP: clientip.From(r, c.snap.TrustedProxies), Time: time.Now(), Ctx: r.Context()}
	if g.opts.GuardLLM != nil {
		gr.LLM = g.opts.GuardLLM(c.snap)
	}
	return &guarded{set: set, req: gr}, nil
}

// request inspects the caller's body (nil: only ip_allowlist and
// time_window run) and returns what to send on. A block answers the
// caller and returns ok false.
func (gd *guarded) request(w http.ResponseWriter, c *call, h http.Header, body []byte) (out []byte, ok bool) {
	kind := bodyOpaque
	if gd.set.Content() && len(body) > 0 {
		kind = kindOf(h, body)
	}
	res, err := gd.inspect(kind, body, guard.ValueOptions{Role: guard.RoleAssistant, Request: true})
	if err != nil {
		c.fail(w, http.StatusBadRequest, errBadRequest, "reading the request body: %v", err)
		return nil, false
	}
	c.note(res)
	if res.Blocked != nil {
		status := res.Status
		if status == 0 {
			status = statusGuardBlocked
		}
		c.fail(w, status, errGuard, "%s", res.Message)
		return nil, false
	}
	gd.vault = res.Vault
	if res.Rewritten {
		return res.Body, true
	}
	return body, true
}

// answer inspects the API's answer and restores redacted request
// values in it. A blocked answer is withheld: 502, the caller did
// nothing wrong.
func (gd *guarded) answer(c *call, h http.Header, body []byte) (out []byte, blocked string) {
	kind := bodyOpaque
	if gd.set.Content() {
		kind = kindOf(h, body)
	}
	res, err := gd.inspect(kind, body, guard.ValueOptions{Role: guard.RoleTool})
	if err == nil {
		c.note(res)
		if b := res.Blocked; b != nil {
			return nil, "the API's answer was withheld by guardrail " + b.Guard + ": " + strings.ReplaceAll(b.Kind, "_", " ") + " detected"
		}
		if res.Rewritten {
			body = res.Body
		}
	}
	if gd.vault != nil {
		body = restore.Bytes(gd.vault, body)
	}
	return body, ""
}

// inspect reads a body as JSON or as one text; opaque bodies are not
// read, but the request guards still run.
func (gd *guarded) inspect(kind bodyKind, body []byte, o guard.ValueOptions) (guard.Result, error) {
	switch kind {
	case bodyJSON:
		res, err := gd.set.InspectValue(body, o, gd.req)
		if err == nil {
			return res, nil
		}
		// Declared JSON that isn't: read it as text instead.
	case bodyOpaque:
		return gd.set.InspectValue(nil, o, gd.req)
	}
	doc, err := json.Marshal(string(body))
	if err != nil {
		return guard.Result{}, err
	}
	res, err := gd.set.InspectValue(doc, o, gd.req)
	if err != nil || !res.Rewritten {
		res.Body = body
		return res, err
	}
	var text string
	if err := json.Unmarshal(res.Body, &text); err != nil {
		return guard.Result{}, err
	}
	res.Body = []byte(text)
	return res, nil
}

// note books what the guards found for the request log.
func (c *call) note(res guard.Result) {
	if s := res.Summary(); s != "" {
		if c.guard != "" {
			c.guard += "; "
		}
		c.guard += s
	}
	c.saved += int64(res.Saved)
	c.drySaved += int64(res.DrySaved)
}
