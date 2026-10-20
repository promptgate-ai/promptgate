// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/evals"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/pipeline"
)

// callTimeout bounds one request from the playground or an eval case.
const callTimeout = 5 * time.Minute

// outcome is a finished request as the UI reports it.
type outcome struct {
	Status   int     `json:"status"`
	Answer   string  `json:"answer,omitempty"`
	Error    string  `json:"error,omitempty"`
	Latency  float64 `json:"latency_ms"`
	TTFB     float64 `json:"ttfb_ms"`
	Input    int64   `json:"input_tokens"`
	Output   int64   `json:"output_tokens"`
	Cost     string  `json:"cost"`
	Model    string  `json:"model,omitempty"`
	Route    string  `json:"route,omitempty"`
	Cache    bool    `json:"cache,omitempty"`
	Fallback string  `json:"fallback,omitempty"`
	Guard    string  `json:"guard,omitempty"`
	Key      string  `json:"key"`
}

// callOpts are how a request is sent.
type callOpts struct {
	User        string // end user, sent in users.header
	ProviderKey string // send as the credential instead of the UI's key
}

// call sends a request through the running gateway — the same pipeline,
// guardrails, limits, budgets and log as every client — as the signed-in
// user's UI key, unless a provider key is given. w receives the answer
// as it arrives when set; the outcome is returned when it is done.
func (u *UI) call(ctx context.Context, s *session, path string, body []byte, o callOpts, w *relay) outcome {
	if u.opts.Gateway == nil {
		return outcome{Status: http.StatusServiceUnavailable, Error: "the gateway is not attached to this UI"}
	}
	events := make(chan event.Event, 1)
	caller := &pipeline.Caller{Observe: func(e event.Event) {
		select {
		case events <- e:
		default:
		}
	}}
	if o.ProviderKey == "" {
		caller.Key = &auth.Key{Name: "ui:" + s.user}
	}
	ctx, cancel := context.WithTimeout(pipeline.WithCaller(ctx, caller), callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return outcome{Status: http.StatusBadRequest, Error: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "127.0.0.1:0" // in-process: access rules see localhost
	if o.ProviderKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.ProviderKey)
	}
	if o.User != "" {
		req.Header.Set(u.opts.Snapshot().Config.Users.Header, o.User)
	}
	if w == nil {
		w = &relay{}
	}
	start := time.Now()
	u.opts.Gateway.ServeHTTP(w, req)
	out := outcome{Status: w.code(), Latency: ms(time.Since(start))}
	if w.sse {
		out.Answer = w.answer.String()
	} else {
		out.Answer = evals.AnswerText(w.buf.Bytes())
	}
	if out.Status >= 400 {
		out.Error, out.Answer = out.Answer, ""
		if out.Error == "" {
			out.Error = strings.TrimSpace(w.buf.String())
		}
	}
	select { // the event follows the last byte by a moment
	case e := <-events:
		u.fill(&out, e)
	case <-time.After(2 * time.Second):
	}
	return out
}

func (u *UI) fill(out *outcome, e event.Event) {
	use := e.Usage()
	out.Input, out.Output = use.Input+use.CacheRead+use.CacheWrite, use.Output
	out.TTFB, out.Key, out.Model, out.Fallback, out.Guard = ms(e.TTFB), e.Key, e.Provider+":"+e.Model, e.Fallback, e.Guard
	x := e.Extras()
	out.Route, out.Cache = x.Rule, x.CacheHit
	out.Cost = "—"
	if u.opts.Cost != nil {
		if c, ok := u.opts.Cost(e); ok {
			out.Cost = usd(c)
		}
	}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// relay is the gateway's ResponseWriter for a UI call: a streamed
// answer is passed on as it arrives (to onDelta), anything else is
// buffered.
type relay struct {
	hdr     http.Header
	status  int
	sse     bool
	buf     bytes.Buffer // a buffered answer, or an error
	pending []byte       // a streamed event not yet complete
	answer  strings.Builder
	onDelta func(string)
}

func (r *relay) Header() http.Header {
	if r.hdr == nil {
		r.hdr = http.Header{}
	}
	return r.hdr
}

func (r *relay) WriteHeader(code int) {
	if r.status != 0 {
		return
	}
	r.status = code
	r.sse = code == http.StatusOK && strings.HasPrefix(r.Header().Get("Content-Type"), "text/event-stream")
}

func (r *relay) code() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

func (r *relay) Write(p []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	if !r.sse {
		return r.buf.Write(p)
	}
	r.pending = append(r.pending, p...)
	for {
		i := bytes.Index(r.pending, []byte("\n\n"))
		if i < 0 {
			break
		}
		r.event(r.pending[:i])
		r.pending = r.pending[i+2:]
	}
	return len(p), nil
}

// Flush is a no-op: deltas are passed on as each event completes.
func (r *relay) Flush() {}

// event reads the text of one streamed event, OpenAI or Anthropic.
func (r *relay) event(ev []byte) {
	for _, line := range bytes.Split(ev, []byte("\n")) {
		data, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Delta struct {
				Text string `json:"text"`
			} `json:"delta"`
		}
		if json.Unmarshal(bytes.TrimSpace(data), &chunk) != nil {
			continue
		}
		text := chunk.Delta.Text
		if len(chunk.Choices) > 0 {
			text = chunk.Choices[0].Delta.Content
		}
		if text != "" {
			r.answer.WriteString(text)
			if r.onDelta != nil {
				r.onDelta(text)
			}
		}
	}
}
