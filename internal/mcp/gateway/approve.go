// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/secretbox"
)

// approvalInput names PromptGate's question among a call's inputRequests.
const approvalInput = "promptgate_approval"

// approvalTTL is how long a question waits for its answer.
const approvalTTL = 10 * time.Minute

// approvalState travels with the agent as requestState (2026-07-28,
// multi round-trip requests): sealed, so the agent can neither read nor
// change it, and bound to the key, the tool and its arguments.
type approvalState struct {
	Key   string `json:"k"`
	Tool  string `json:"t"`
	Args  string `json:"a"` // SHA-256 of the arguments
	Exp   int64  `json:"e"`
	Nonce string `json:"n"`
	// Granted: the person said yes, and the server asked for input of
	// its own; Inner is the server's requestState (absent: none).
	Granted bool    `json:"g,omitzero"`
	Inner   *string `json:"i,omitzero"`
}

// approvals seals approval states with a key that lives in memory: a
// restart asks again. A state opens once.
type approvals struct {
	box  *secretbox.Box
	mu   sync.Mutex
	used map[string]time.Time // nonce → expiry
}

func newApprovals() *approvals {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := secretbox.New(key)
	return &approvals{box: box, used: map[string]time.Time{}}
}

func (a *approvals) seal(st approvalState) string {
	st.Exp, st.Nonce = time.Now().Add(approvalTTL).Unix(), rand.Text()
	b, _ := json.Marshal(st)
	return base64.RawURLEncoding.EncodeToString(a.box.Seal(b, "mcp approval"))
}

var errStale = errors.New("approval state expired, used or not PromptGate's")

func (a *approvals) open(s string) (approvalState, error) {
	var st approvalState
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return st, errStale
	}
	plain, err := a.box.Open(raw, "mcp approval")
	if err != nil || json.Unmarshal(plain, &st) != nil {
		return st, errStale
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for n, exp := range a.used {
		if now.Unix() > exp.Unix() {
			delete(a.used, n)
		}
	}
	if now.Unix() > st.Exp {
		return st, errStale
	}
	if _, seen := a.used[st.Nonce]; seen {
		return st, errStale
	}
	a.used[st.Nonce] = time.Unix(st.Exp, 0)
	return st, nil
}

// argsDigest identifies a call's arguments however the agent spells
// them: object keys in any order, any spacing.
func argsDigest(args jsontext.Value) string {
	var v any
	if len(args) > 0 {
		_ = json.Unmarshal(args, &v)
	}
	b, _ := json.Marshal(v, json.Deterministic(true))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// approve holds a call that needs a person's yes: it asks through the
// agent (elicitation), and lets the call through once the answer is
// accept. params loses PromptGate's own fields on the way. The returned
// state is set when the call was approved; forward's answer goes
// through wrap with it.
func (g *Gateway) approve(ctx context.Context, rq *req, c *call, name string, class config.AccessClass, params *jsontext.Value) (*approvalState, *mcp.Message) {
	if !rq.key.Approve.Needs(class) {
		return nil, nil
	}
	digest := argsDigest(member(*params, "arguments"))
	if raw := member(*params, "requestState"); raw != nil {
		var s string
		_ = json.Unmarshal(raw, &s)
		if st, err := g.approvals.open(s); err == nil && st.Key == rq.key.Name && st.Tool == name && st.Args == digest {
			return g.answered(ctx, rq, c, name, class, st, params)
		}
	}
	if rq.era != mcp.EraModern {
		if rq.sess != nil && rq.sess.elicit && rq.stream != nil {
			return nil, g.askSession(ctx, rq, c, name, class, member(*params, "arguments"))
		}
		return nil, cantAsk(rq, c, name, class)
	}
	if rm, _ := mcp.ReadMeta(*params); !elicitsForm(rm.ClientCapabilities) {
		return nil, cantAsk(rq, c, name, class)
	}
	c.status, c.guard = 202, "approval: asked "+string(class)
	return nil, result(map[string]any{"resultType": mcp.ResultInputRequired,
		"inputRequests": map[string]any{approvalInput: map[string]any{"method": "elicitation/create", "params": map[string]any{
			"mode": "form", "message": approvalMessage(name, class, rq.key.Name, member(*params, "arguments")),
			"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}},
		"requestState": g.approvals.seal(approvalState{Key: rq.key.Name, Tool: name, Args: digest})})
}

// cantAsk refuses a call that needs an approval the client can't give.
func cantAsk(rq *req, c *call, name string, class config.AccessClass) *mcp.Message {
	c.status, c.guard = 403, "approval: blocked "+string(class)
	return mcp.NewError(nil, mcp.Errorf(mcp.CodeMissingRequiredClientCapability,
		"%s needs a person's approval (approve: %s), and this client can't ask: it declares no elicitation", name, rq.key.Approve).
		WithData(map[string]any{"requiredCapabilities": map[string]any{"elicitation": map[string]any{"form": map[string]any{}}}}))
}

// answered handles a call that carries one of PromptGate's states: the
// person's answer, or a server's own round trip after a yes.
func (g *Gateway) answered(ctx context.Context, rq *req, c *call, name string, class config.AccessClass, st approvalState, params *jsontext.Value) (*approvalState, *mcp.Message) {
	if st.Granted {
		if st.Inner != nil {
			v, _ := json.Marshal(*st.Inner)
			*params, _ = jsonsniff.Set(*params, "requestState", v)
		} else {
			*params, _ = jsonsniff.Remove(*params, "requestState")
		}
		return &st, nil
	}
	var answers map[string]struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(member(*params, "inputResponses"), &answers)
	*params, _ = jsonsniff.Remove(*params, "requestState")
	*params, _ = jsonsniff.Remove(*params, "inputResponses")
	action := answers[approvalInput].Action
	g.auditAnswer(ctx, rq, name, class, action)
	if action != "accept" {
		c.status, c.guard = 403, "approval: blocked "+string(class)
		return nil, result(map[string]any{"isError": true, "content": []map[string]string{{"type": "text",
			"text": "The user did not approve " + name + " (" + action + "); it was not called."}}})
	}
	return &st, nil
}

// wrap keeps an approval across the server's own round trips: its
// requestState goes inside PromptGate's, sealed and marked granted.
func (g *Gateway) wrap(st *approvalState, resp *mcp.Message) *mcp.Message {
	if st == nil || resp == nil || resp.Result == nil || resp.Error != nil || mcp.ResultType(resp.Result) != mcp.ResultInputRequired {
		return resp
	}
	next := approvalState{Key: st.Key, Tool: st.Tool, Args: st.Args, Granted: true}
	if raw := member(resp.Result, "requestState"); raw != nil {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			next.Inner = &s
		}
	}
	v, _ := json.Marshal(g.approvals.seal(next))
	if out, err := jsonsniff.Set(resp.Result, "requestState", v); err == nil {
		resp.Result = out
	}
	return resp
}

// auditAnswer puts the person's answer into the audit trail.
func (g *Gateway) auditAnswer(ctx context.Context, rq *req, name string, class config.AccessClass, action string) {
	if g.opts.Audit == nil {
		return
	}
	act := "tool.approved"
	if action != "accept" {
		act = "tool.declined"
	}
	_ = g.opts.Audit(context.WithoutCancel(ctx), audit.Entry{Actor: "mcp:" + rq.key.Name, Action: act, IP: rq.ip.String(),
		Detail: name + " (" + string(class) + "), answer " + action})
}

// elicitsForm reports whether client capabilities declare form
// elicitation; elicitation: {} counts as form.
func elicitsForm(caps jsontext.Value) bool {
	var c struct {
		Elicitation *struct {
			Form *struct{} `json:"form"`
			URL  *struct{} `json:"url"`
		} `json:"elicitation"`
	}
	if json.Unmarshal(caps, &c) != nil || c.Elicitation == nil {
		return false
	}
	return c.Elicitation.Form != nil || c.Elicitation.URL == nil
}

func approvalMessage(name string, class config.AccessClass, key string, args jsontext.Value) string {
	a := string(args)
	if len(a) > 600 {
		a = a[:600] + "…"
	}
	if a == "" {
		a = "{}"
	}
	return "PromptGate: allow " + name + " (" + string(class) + "s) for key \"" + key + "\"?\nArguments: " + a
}
