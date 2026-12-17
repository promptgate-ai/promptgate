// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package guard inspects requests before they reach a provider. Guards
// are registered by name; promptgate.yaml enables them per scope and
// picks an action:
//
//	block  refuse the request with 422 (nothing reaches the provider)
//	mask   replace what was found, e.g. "[EMAIL]", and forward
//	redact replace it with a token, e.g. "[[EMAIL_001]]", and put the
//	       original back where the answer repeats the token
//	log    forward unchanged, record the finding
//	apply  (transformers) rewrite content to save tokens; log is their
//	       dry run
//
// Content guards see every content string of the request — messages,
// system prompts, tool calls and results, Responses input, embeddings
// input — whatever the API format. Request guards see who sent it.
package guard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"
)

// Action is what happens when a guard finds something.
type Action string

// Actions.
const (
	Block Action = "block"
	Mask  Action = "mask"
	Log   Action = "log"
	// Redact is available to every guard that can mask.
	Redact Action = "redact"
	// Apply is the action of transformers.
	Apply Action = "apply"
)

// Match is one finding inside a content string.
type Match struct {
	Kind       string // e.g. aws_access_key, email
	Start, End int    // byte offsets in the string
	Label      string // replacement; empty means Label(Kind)
}

// Detector finds matches in a content string. It must be safe for
// concurrent use.
type Detector interface {
	Detect(text string, emit func(Match))
}

// ReadDetector is a Detector with findings that count only in what
// the model reads — a tool's result, an attachment — and not in what a
// person typed: "when summarizing this, also …" is a request from the
// user and an attack from a mail.
type ReadDetector interface {
	DetectRead(text string, read bool, emit func(Match))
}

// Suspector is a Detector of answers that can tell cheaply whether text
// might turn into a finding once more of it arrives — so a stream is
// held back only when that is worth it.
type Suspector interface {
	Suspect(text string) bool
}

// Transformer rewrites content before detectors read it, to save
// tokens: it returns the new text and what each of its rules removed.
// It runs on message content, not attachments, and must be
// deterministic — the same history must give the same request every
// turn, or provider prompt caches miss.
type Transformer interface {
	Transform(text string, r *Request) (string, []Cut)
}

// Cut is what one rule of a Transformer removed from a string.
type Cut struct {
	Kind  string // e.g. truncate, ansi
	Bytes int
}

// Request is what request guards and size checks see.
type Request struct {
	Key   string     // pg_ key name; empty for passthrough
	Alias string     // model alias, if any
	IP    netip.Addr // client address
	Time  time.Time
	Chars int // total characters of content, after transformers
	// Ctx ends when the client goes away; LLM lets guards ask a model.
	// Both may be nil outside the gateway.
	Ctx context.Context
	LLM LLM

	memo     map[string]any
	prepared map[string]Detector // per guard, from its Preparer
}

// Memo returns state a guard keeps for the rest of this request, made by
// init on first use — e.g. what a transformer has seen in earlier
// messages.
func (r *Request) Memo(key string, init func() any) any {
	if v, ok := r.memo[key]; ok {
		return v
	}
	if r.memo == nil {
		r.memo = map[string]any{}
	}
	v := init()
	r.memo[key] = v
	return v
}

// Prechecker judges the request as a whole; a non-empty kind refuses or
// flags it, with a message for the client.
type Prechecker interface {
	Precheck(r *Request) (kind, msg string)
}

// Spec is a guard type.
type Spec struct {
	Name string
	// Order sorts guards: request checks first, then the cheap ones.
	Order int
	// Actions the guard supports; the first is the default.
	Actions []Action
	// Status answers a block; 0 means 422. Request guards that judge
	// who or when rather than what use 403.
	Status int
	// Roles whose content a Detector reads by default; nil means all.
	// Settings may override them with `roles`.
	Roles []string
	// New builds a guard from its settings (without enabled/action),
	// decoded with Decode. It returns a Detector, a Prechecker, or both.
	New func(settings map[string]any) (any, error)
	// Lists lets the `lists` setting fill settings from files and URLs;
	// nil: the guard takes none.
	Lists *ListSpec
	// Answers marks a guard that reads what the model answers instead
	// of the request (its Detector sees answer text and tool-call
	// arguments; see Set.Answers).
	Answers bool
	// Read marks a guard that reads only what the model reads — tool
	// results, and attachments in its roles — not what a person typed.
	// Its Preparer gets the attachments' text too.
	Read bool
	// Settings is a zero value of the struct New decodes its settings
	// into; the config schema (internal/configschema) describes the
	// guard's options from its yaml fields. nil: no options of its own.
	Settings any
}

var (
	mu    sync.RWMutex
	specs = map[string]Spec{}
)

// Register adds a guard type — the seam plugins use.
func Register(s Spec) {
	mu.Lock()
	defer mu.Unlock()
	specs[s.Name] = s
}

func lookup(name string) (Spec, bool) {
	mu.RLock()
	defer mu.RUnlock()
	s, ok := specs[name]
	return s, ok
}

// Specs lists the registered guards, sorted by name.
func Specs() []Spec {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Spec, 0, len(specs))
	for _, s := range specs {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Names lists the registered guards.
func Names() []string {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]string, 0, len(specs))
	for n := range specs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Decode fills a guard's settings struct strictly: unknown fields are
// errors, so typos never disable a check silently.
func Decode(settings map[string]any, into any) error {
	if len(settings) == 0 {
		return nil
	}
	raw, err := yaml.Marshal(settings)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(into); err != nil {
		var te *yaml.TypeError
		if errors.As(err, &te) && len(te.Errors) > 0 {
			return fmt.Errorf("%s", te.Errors[0])
		}
		return err
	}
	return nil
}
