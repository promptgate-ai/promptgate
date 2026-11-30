// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/answer"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
)

// How much of an answer is held back before the client sees any of it.
const (
	holdMin    = 160     // streamed text checked before the first byte goes out
	holdText   = 1 << 10 // … when it holds a word a command starts with
	holdMax    = 8 << 20 // a buffered answer larger than this goes out unchecked
	scanWindow = 512     // what a streamed string's check reaches back
)

// errAnswerBlocked ends forwarding once a guard blocked the answer.
var errAnswerBlocked = errors.New("answer blocked by a guardrail")

// answerGuard sits right before the client and reads the answer with
// the answer guards (commands). A buffered answer is held whole; a
// stream until its first holdMin bytes of text are checked — holdText
// when they hold a word a command starts with — or to its end once it
// calls a tool. The poisoned-template attack puts its command first, so
// it is refused before anything reaches the agent, while ordinary text
// flows almost at once.
// After that the stream passes through, still read; a command found
// then ends it with an error event.
type answerGuard struct {
	w      http.ResponseWriter
	check  *guard.AnswerCheck
	family Family
	stream *answer.Stream // nil until a streamed answer starts
	format answer.Format

	status   int
	held     bytes.Buffer
	released bool
	blocked  bool
	suspect  bool // the held text has a word a command starts with
	findings []guard.Finding
	seen     map[string]bool             // finding kinds reported
	text     map[string]*strings.Builder // per channel: the string so far
	upto     map[string]int              // per channel: checked up to
}

func newAnswerGuard(w http.ResponseWriter, check *guard.AnswerCheck, fam Family, f answer.Format) *answerGuard {
	return &answerGuard{w: w, check: check, family: fam, format: f, seen: map[string]bool{},
		text: map[string]*strings.Builder{}, upto: map[string]int{}}
}

func (g *answerGuard) Header() http.Header { return g.w.Header() }

// WriteHeader waits: the status goes out with the first released byte,
// or is replaced by a refusal.
func (g *answerGuard) WriteHeader(status int) {
	if g.status != 0 {
		return
	}
	g.status = status
	if strings.HasPrefix(g.w.Header().Get("Content-Type"), "text/event-stream") && status < 300 {
		g.stream = answer.NewStream(g.format)
	}
}

func (g *answerGuard) Write(p []byte) (int, error) {
	if g.status == 0 {
		g.WriteHeader(http.StatusOK)
	}
	switch {
	case g.blocked:
		return 0, errAnswerBlocked
	case g.status >= 300: // an error from the provider: nothing to read
		g.release()
		return g.w.Write(p)
	case g.stream == nil:
		if g.released {
			return g.w.Write(p)
		}
		g.held.Write(p)
		if g.held.Len() > holdMax { // too big to hold: let it go unchecked
			g.release()
		}
		return len(p), nil
	}
	_ = g.stream.Feed(p, g.piece)
	if g.blocked {
		if g.released { // part went out: end the stream with an error event
			g.endStream()
		}
		return 0, errAnswerBlocked
	}
	if g.released {
		return g.w.Write(p)
	}
	g.held.Write(p)
	hold := holdMin
	if g.suspect {
		hold = holdText
	}
	if !g.stream.Tool && g.stream.Text >= hold || g.held.Len() > holdMax {
		g.release()
	}
	return len(p), nil
}

// piece checks a new fragment of the answer; channel "" is a whole
// string, others are joined and checked with some text before.
func (g *answerGuard) piece(channel, frag string) {
	text := frag
	if channel != "" {
		b := g.text[channel]
		if b == nil {
			b = &strings.Builder{}
			g.text[channel] = b
		}
		b.WriteString(frag)
		all := b.String()
		text = all[max(0, g.upto[channel]-scanWindow):]
		g.upto[channel] = len(all)
	}
	g.inspect(text)
}

func (g *answerGuard) inspect(text string) {
	if !g.released && !g.suspect {
		g.suspect = g.check.Suspect(text)
	}
	fs, block := g.check.Check(text)
	for _, f := range fs {
		if key := f.Guard + "/" + f.Kind; !g.seen[key] {
			g.seen[key] = true
			g.findings = append(g.findings, f)
		}
	}
	g.blocked = g.blocked || block
}

func (g *answerGuard) Flush() {
	if g.released && !g.blocked {
		_ = http.NewResponseController(g.w).Flush()
	}
}

// release sends the status and what was held.
func (g *answerGuard) release() {
	if g.released {
		return
	}
	g.released = true
	g.w.WriteHeader(g.status)
	_, _ = g.w.Write(g.held.Bytes())
	g.held.Reset()
}

// finish ends the answer once forwarding returned: a held buffered
// answer is read whole, and goes out or is refused.
func (g *answerGuard) finish() {
	if g.status == 0 || g.released && !g.blocked {
		return
	}
	if !g.released && g.stream == nil && !g.blocked {
		for _, s := range answer.Strings(g.held.Bytes()) {
			g.inspect(s)
		}
	}
	switch {
	case g.blocked && !g.released:
		for _, k := range []string{"Content-Length", "Content-Encoding"} {
			g.w.Header().Del(k)
		}
		writeError(g.w, g.family, StatusGuardBlocked, g.message())
	case !g.released:
		g.release()
	}
}

// endStream tells a client mid-stream that the rest was refused.
func (g *answerGuard) endStream() {
	msg, _ := json.Marshal(g.message())
	body := []byte(`{"type":"error","error":{"type":"guardrail_blocked","message":` + string(msg) + `}}`)
	_ = sse.Write(g.w, "error", body)
	_ = http.NewResponseController(g.w).Flush()
}

func (g *answerGuard) message() string { return g.check.Message(g.findings) }

// summary is the findings as the request log shows guardrail findings.
func (g *answerGuard) summary() string {
	r := guard.Result{Findings: slices.Clone(g.findings)}
	return r.Summary()
}

// answerGuardFor wraps the client's writer when answer guards apply to
// the request and its route answers with model text.
func (x *exchange) answerGuardFor(w http.ResponseWriter) *answerGuard {
	if x.answers == nil {
		return nil
	}
	f, ok := answer.FormatOf(x.rt.path)
	if x.rt.gateway {
		f, ok = answer.Chat, true // endpoints answer like Chat Completions
	}
	if !ok {
		return nil
	}
	return newAnswerGuard(w, x.answers, x.rt.family, f)
}

// answered finishes the answer guard of a forwarded answer and puts
// what it found into the log: a refusal before the client saw anything
// is a 422, one mid-stream an error on the row.
func (x *exchange) answered(g *answerGuard) {
	if g == nil {
		return
	}
	g.finish()
	if s := g.summary(); s != "" {
		x.ev.Guard = strings.TrimPrefix(x.ev.Guard+"; "+s, "; ")
	}
	if !g.blocked {
		return
	}
	x.tee = nil // a refused answer is neither cached nor part of a session
	x.ev.Err = errors.New(g.message())
	if !g.released {
		x.ev.Status = StatusGuardBlocked
	}
}
