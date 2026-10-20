// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/session"
)

// SessionHeader carries a session id: in the response of every request to
// an endpoint with sessions, and from the client to continue one (the
// body field session_id works too).
const SessionHeader = "X-PromptGate-Session"

// sessionState is one request's part in a session.
type sessionState struct {
	id      string
	scope   session.Scope
	history int // messages that came from the session, not the client
}

// loadSession puts an endpoint session's history in front of the new
// messages. Without an id a new session starts; an unknown, expired or
// foreign id is 404, so ids can't be probed.
func loadSession(h *Engine, x *exchange) *rejection {
	ep := x.ep
	id := x.r.Header.Get(SessionHeader)
	var f [1]jsonsniff.Field
	if ep != nil && jsonsniff.FindInto(x.body, f[:], "session_id") == nil && f[0].Found {
		if s, ok := f[0].String(x.body); ok && id == "" {
			id = s
		}
		x.body, _ = jsonsniff.Remove(x.body, "session_id")
		_ = jsonsniff.FindInto(x.body, x.fields[:], sniffKeys...)
	}
	if ep == nil {
		return nil
	}
	if ep.Config.Sessions == nil {
		if id != "" {
			return reject(http.StatusBadRequest, "endpoint "+ep.Slug+" keeps no sessions")
		}
		return nil
	}
	st := &sessionState{id: id, scope: session.Scope{Endpoint: ep.Slug, Key: x.ev.Key, User: x.ev.User, Format: x.rt.family.format()}}
	var hist []json.RawMessage
	if id == "" {
		st.id = session.NewID()
	} else {
		var ok bool
		if hist, ok = h.sessions.History(id, st.scope, x.start); !session.ValidID(id) || !ok {
			return reject(http.StatusNotFound, "no session "+quote(id)+" for this endpoint, key and user (it may have expired)")
		}
	}
	cfg := ep.Config.Sessions
	if len(hist) > 0 {
		var newCount int
		if l, err := messageList(x.body); err == nil {
			newCount = len(l)
		}
		fitted := session.Fit(hist, cfg.MaxMessages-min(newCount, cfg.MaxMessages), cfg.MaxTokens)
		if len(fitted) < len(hist) && cfg.Overflow == "reject" {
			return reject(http.StatusConflict, "session "+id+" is full ("+strconv.Itoa(len(hist))+" messages); start a new one")
		}
		body, err := withHistory(x.body, fitted, x.rt.family)
		if err != nil {
			return reject(http.StatusBadRequest, "session: "+err.Error())
		}
		x.body, st.history = body, len(fitted)
		if err := jsonsniff.FindInto(x.body, x.fields[:], sniffKeys...); err != nil {
			return reject(http.StatusBadRequest, "request body is not valid JSON")
		}
	}
	x.sess, x.ev.Ext().Session = st, st.id
	x.w.Header().Set(SessionHeader, st.id)
	return nil
}

// withHistory inserts history before the client's messages, after any
// leading system messages (OpenAI).
func withHistory(body []byte, hist []json.RawMessage, fam Family) ([]byte, error) {
	f, err := jsonsniff.Find(body, "messages")
	if err != nil || !f[0].Found {
		return body, err
	}
	list, err := messageList(body)
	if err != nil {
		return nil, err
	}
	at := 0
	if fam != FamilyAnthropic {
		for at < len(list) && (roleOf(list[at]) == "system" || roleOf(list[at]) == "developer") {
			at++
		}
	}
	out := make([]json.RawMessage, 0, len(list)+len(hist))
	out = append(append(append(out, list[:at]...), hist...), list[at:]...)
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return jsonsniff.Replace(body, f[0], raw), nil
}

func messageList(body []byte) ([]json.RawMessage, error) {
	f, err := jsonsniff.Find(body, "messages")
	if err != nil || !f[0].Found {
		return nil, err
	}
	var list []json.RawMessage
	err = json.Unmarshal(f[0].Raw(body), &list)
	return list, err
}

func roleOf(m json.RawMessage) string {
	var r struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(m, &r)
	return r.Role
}

// saveTurn appends this request's new messages — as the provider saw
// them, after guardrails — and the answer to the session.
func (h *Engine) saveTurn(x *exchange, answer json.RawMessage) {
	st, ep := x.sess, x.ep
	if st == nil || answer == nil {
		return
	}
	list, err := messageList(x.body)
	if err != nil {
		return
	}
	skip := st.history
	if x.rt.family != FamilyAnthropic {
		for i := 0; i < len(list) && (roleOf(list[i]) == "system" || roleOf(list[i]) == "developer"); i++ {
			skip++
		}
	}
	if skip > len(list) {
		return
	}
	cfg := ep.Config.Sessions
	turn := append(append([]json.RawMessage(nil), list[skip:]...), answer)
	h.sessions.Append(st.id, st.scope, session.Limits{TTL: cfg.TTLOrDefault(), MaxMessages: cfg.MaxMessages,
		MaxTokens: cfg.MaxTokens}, x.start, turn...)
}
