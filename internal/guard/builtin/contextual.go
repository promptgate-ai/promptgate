// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

// contextual finds personal data that has no fixed format — names,
// postal addresses, dates of birth, or kinds you describe — by asking a
// model. The model only lists what it found; PromptGate locates those
// strings in the text itself and masks, redacts, blocks or logs them
// like any other finding, so the model never rewrites the request.
// Answers are cached per text, process-wide and across config reloads:
// a conversation resent every turn costs a call for its new messages
// only.
type contextual struct {
	ProviderName string          `yaml:"provider"`
	Model        string          `yaml:"model"`
	Kinds        []string        `yaml:"kinds"`  // default person_name, address
	Custom       []customKind    `yaml:"custom"` // kinds described in your words
	MinChars     int             `yaml:"min_chars"`
	ChunkChars   int             `yaml:"chunk_chars"`
	MaxCalls     int             `yaml:"max_calls"` // per request
	Concurrency  int             `yaml:"concurrency"`
	Timeout      config.Duration `yaml:"timeout"`
	OnError      string          `yaml:"on_error"` // allow (default) or block

	kinds  map[string]string // kind → description
	prompt string
	cache  *entityCache
	spec   *contextualSpec
}

// contextualSpec is what sets the guards that ask a model apart.
type contextualSpec struct {
	builtIn  map[string]string // kind → how the model is told about it
	defaults []string          // kinds when none are set
	maxCalls int
	what     string // in messages: "personal data"
	prompt   func(kinds map[string]string) string
	// read: the guard reads what the model reads, where a quote is
	// found despite invisible characters, and a kind the model makes up
	// counts as fallback.
	read     bool
	fallback string
	asked    map[string]string // kind → the name the model is shown
}

var piiSpec = &contextualSpec{builtIn: contextualKinds, defaults: []string{"person_name", "address"},
	maxCalls: 8, what: "personal data", prompt: contextualPrompt}

type customKind struct {
	Kind        string `yaml:"kind"`
	Description string `yaml:"description"`
}

// contextualKinds are the built-in kinds and how the model is told
// about them.
var contextualKinds = map[string]string{
	"person_name":   "names of real people — first, last or full names; not companies, products, places or fictional characters",
	"address":       "postal addresses — street and house number, postcode with city, or both",
	"date_of_birth": "someone's date of birth",
}

func newContextual(settings map[string]any) (any, error) { return newAsking(settings, piiSpec) }

// newAsking builds a guard that asks a model, as spec says.
func newAsking(settings map[string]any, spec *contextualSpec) (*contextual, error) {
	c := &contextual{MinChars: 12, ChunkChars: 8000, MaxCalls: spec.maxCalls, Concurrency: 4,
		Timeout: config.Duration(10 * time.Second), OnError: "allow", spec: spec}
	if err := guard.Decode(settings, c); err != nil {
		return nil, err
	}
	switch {
	case c.ProviderName == "" || c.Model == "":
		return nil, errors.New("provider and model are required")
	case c.OnError != "allow" && c.OnError != "block":
		return nil, errors.New("on_error must be allow or block")
	case c.MinChars < 0 || c.ChunkChars < 500 || c.MaxCalls < 1 || c.Concurrency < 1 || c.Timeout <= 0:
		return nil, errors.New("min_chars ≥ 0, chunk_chars ≥ 500, max_calls, concurrency and timeout ≥ 1")
	}
	c.kinds = map[string]string{}
	kinds := c.Kinds
	if kinds == nil {
		kinds = spec.defaults
	}
	for _, k := range kinds {
		d, ok := spec.builtIn[k]
		if !ok {
			return nil, fmt.Errorf("unknown kind %q (built in: %s; describe others under custom)", k, strings.Join(slices.Sorted(maps.Keys(spec.builtIn)), ", "))
		}
		c.kinds[k] = d
	}
	for i, k := range c.Custom {
		if k.Kind == "" || k.Description == "" || !isKindName(k.Kind) {
			return nil, fmt.Errorf("custom[%d]: kind (lowercase letters, digits, _) and description are required", i)
		}
		c.kinds[k.Kind] = k.Description
	}
	if len(c.kinds) == 0 {
		return nil, errors.New("no kinds left to detect")
	}
	c.prompt = spec.prompt(c.kinds)
	c.cache = answers
	return c, nil
}

func isKindName(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') })
}

func (c *contextual) Provider() string { return c.ProviderName }

// Prepare asks the model about every text not answered from the cache,
// chunk by chunk and several at a time, and returns a detector for the
// entities found.
func (c *contextual) Prepare(texts []string, r *guard.Request) (guard.Detector, *guard.Failure) {
	found := &entities{read: c.spec.read}
	var todo []string
	for _, t := range texts {
		if len([]rune(t)) < c.MinChars {
			continue
		}
		for _, chunk := range chunks(t, c.ChunkChars) {
			if es, ok := c.cache.get(c.key(chunk)); ok {
				found.add(es)
			} else if !slices.Contains(todo, chunk) {
				todo = append(todo, chunk)
			}
		}
	}
	if len(todo) == 0 {
		return found, nil
	}
	if len(todo) > c.MaxCalls {
		return found, c.fail("too_much_content", fmt.Sprintf("%d new texts to check, max_calls is %d", len(todo), c.MaxCalls))
	}
	if r.LLM == nil {
		return found, c.fail("unavailable", "no model available")
	}
	ctx := r.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.Timeout))
	defer cancel()
	results, err := c.ask(ctx, r.LLM, todo)
	if err != nil {
		return found, c.fail("unavailable", err.Error())
	}
	for i, es := range results {
		c.cache.put(c.key(todo[i]), es)
		found.add(es)
	}
	return found, nil
}

func (c *contextual) fail(kind, why string) *guard.Failure {
	return &guard.Failure{Kind: kind, Block: c.OnError == "block",
		Message: "Request blocked: " + c.spec.what + " couldn't be checked (" + why + ")."}
}

// key identifies a chunk's answer: the same text checked for other
// kinds or by another model is a different question. A hash keeps the
// cache small; a collision could only make it look for a string that
// isn't in the text.
func (c *contextual) key(chunk string) [32]byte {
	h := sha256.New()
	for _, s := range []string{c.ProviderName, c.Model, c.prompt, chunk} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return [32]byte(h.Sum(nil))
}
