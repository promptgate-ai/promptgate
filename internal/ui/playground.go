// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/evals"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// playPage is the playground's data.
type playPage struct {
	Mode                      string // endpoint, model, raw
	Endpoint                  string
	Endpoints                 []playEndpoint
	Models                    []string
	RawPath, RawBody, RawNote string
	Passthrough               bool // the gateway only takes clients' own provider keys
	UserHeader, UIKey         string
}

type playEndpoint struct {
	Name     string
	Messages bool
	Vars     []varRow
}

func (u *UI) playground(w http.ResponseWriter, r *http.Request, s *session) {
	snap := u.opts.Snapshot()
	q := r.URL.Query()
	p := playPage{Mode: "model", Endpoint: q.Get("endpoint"), UserHeader: snap.Config.Users.Header, UIKey: "ui:" + s.user,
		Passthrough: snap.Config.Auth.Mode == config.AuthPassthrough}
	for _, e := range snap.Endpoints.All() {
		pe := playEndpoint{Name: e.Slug, Messages: e.Messages || e.Input != nil}
		for _, v := range e.Vars {
			pe.Vars = append(pe.Vars, viewVar(v, e.Config, ""))
		}
		p.Endpoints = append(p.Endpoints, pe)
	}
	if p.Endpoint != "" || (len(p.Endpoints) > 0 && q.Get("replay") == "") {
		p.Mode = "endpoint"
	}
	if p.Endpoint == "" && len(p.Endpoints) > 0 {
		p.Endpoint = p.Endpoints[0].Name
	}
	for n := range snap.Aliases {
		p.Models = append(p.Models, n)
	}
	slices.Sort(p.Models)
	if id, err := strconv.ParseInt(q.Get("replay"), 10, 64); err == nil {
		p.Mode = "raw"
		row, req, _, err := u.opts.Requests.Get(r.Context(), id)
		switch {
		case errors.Is(err, store.ErrNoRow):
			p.RawNote = fmt.Sprintf("There is no request %d.", id)
		case errors.Is(err, store.ErrSealed):
			p.RawNote = fmt.Sprintf("Request %d can't be replayed: %v.", id, err)
		case err != nil:
			u.fail(w, "replay", err)
			return
		case len(req) == 0:
			p.RawNote = fmt.Sprintf("Request %d was logged without its body — turn on logging.bodies to replay requests.", id)
		default:
			if p.RawPath, req, err = evals.Replay(row, req, ""); err != nil {
				p.RawNote = err.Error()
				break
			}
			p.RawBody = pretty(req)
			p.RawNote = fmt.Sprintf("Request %d as the provider got it (after guardrails), aimed at %s:%s. Change the model to compare.", id, row.Provider, row.Model)
		}
	}
	u.render(w, r, s, http.StatusOK, "playground", page{Title: "Playground", Active: "playground", Data: p})
}

// runRequest is what the playground posts.
type runRequest struct {
	Mode        string            `json:"mode"`
	Endpoint    string            `json:"endpoint"`
	Variables   map[string]string `json:"variables"`
	Input       string            `json:"input"`
	Model       string            `json:"model"`
	System      string            `json:"system"`
	Prompt      string            `json:"prompt"`
	Temperature string            `json:"temperature"`
	MaxTokens   string            `json:"max_tokens"`
	Path        string            `json:"path"`
	Body        string            `json:"body"`
	Stream      bool              `json:"stream"`
	User        string            `json:"user"`
	ProviderKey string            `json:"provider_key"`
}

// build turns the form into a gateway path and body.
func (u *UI) build(rq runRequest) (string, []byte, error) {
	snap := u.opts.Snapshot()
	switch rq.Mode {
	case "endpoint":
		e, ok := snap.Endpoints.Get(rq.Endpoint)
		if !ok {
			return "", nil, fmt.Errorf("no endpoint %q", rq.Endpoint)
		}
		req := map[string]any{"stream": rq.Stream}
		if e.Messages || e.Input != nil {
			req["messages"] = []map[string]string{{"role": "user", "content": rq.Input}}
		} else {
			vars := map[string]any{}
			for _, v := range e.Vars {
				row := viewVar(v, e.Config, rq.Variables[v.Name])
				if x := sampleValue(row); x != nil {
					vars[v.Name] = x
				}
			}
			req["variables"] = vars
		}
		b, err := json.Marshal(req)
		return snap.Config.Surfaces.AIGateway.Mount + "/" + e.Slug, b, err
	case "model":
		if strings.TrimSpace(rq.Model) == "" {
			return "", nil, errors.New("pick a model")
		}
		var msgs []map[string]string
		if rq.System != "" {
			msgs = append(msgs, map[string]string{"role": "system", "content": rq.System})
		}
		msgs = append(msgs, map[string]string{"role": "user", "content": rq.Prompt})
		req := map[string]any{"model": strings.TrimSpace(rq.Model), "messages": msgs, "stream": rq.Stream}
		if t, err := strconv.ParseFloat(rq.Temperature, 64); err == nil {
			req["temperature"] = t
		}
		if n, err := strconv.Atoi(rq.MaxTokens); err == nil && n > 0 {
			req["max_tokens"] = n
		}
		b, err := json.Marshal(req)
		return "/v1/chat/completions", b, err
	case "raw":
		if !strings.HasPrefix(rq.Path, "/v1/") && !strings.HasPrefix(rq.Path, snap.Config.Surfaces.AIGateway.Mount+"/") {
			return "", nil, errors.New("the path must be an API route (/v1/… or the AI Gateway's)")
		}
		if !json.Valid([]byte(rq.Body)) {
			return "", nil, errors.New("the body is not valid JSON")
		}
		return rq.Path, []byte(rq.Body), nil
	}
	return "", nil, fmt.Errorf("unknown mode %q", rq.Mode)
}

// playRun sends the playground's request and streams the answer back as
// server-sent events: "delta" text pieces, then "done" with the outcome.
func (u *UI) playRun(w http.ResponseWriter, r *http.Request, s *session) {
	var rq runRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConfigBytes)).Decode(&rq); err != nil {
		http.Error(w, "bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	path, body, err := u.build(rq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	fl, _ := w.(http.Flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	var mu sync.Mutex
	send := func(event string, v any) {
		b, _ := json.Marshal(v)
		mu.Lock()
		defer mu.Unlock()
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		if fl != nil {
			fl.Flush()
		}
	}
	rel := &relay{onDelta: func(t string) { send("delta", t) }}
	out := u.call(r.Context(), s, path, body, callOpts{User: rq.User, ProviderKey: rq.ProviderKey}, rel)
	if out.Answer != "" && !rel.sse {
		send("delta", out.Answer)
	}
	out.Answer = "" // the deltas carried it
	send("done", out)
}
