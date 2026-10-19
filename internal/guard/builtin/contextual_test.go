// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/llm"
)

// fakeLLM answers with what reply returns for the text it is given.
type fakeLLM struct {
	calls atomic.Int32
	mu    sync.Mutex
	seen  []*llm.Request
	reply func(text string) (string, error)
}

func (f *fakeLLM) Chat(_ context.Context, provider, model string, req *llm.Request) (*llm.Response, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.seen = append(f.seen, req)
	f.mu.Unlock()
	if provider != "openai" || model != "gpt-4o-mini" {
		return nil, errors.New("wrong model")
	}
	text := req.Messages[0].Parts[0].Text
	answer, err := f.reply(text)
	if err != nil {
		return nil, err
	}
	return &llm.Response{Parts: []llm.Part{{Type: llm.PartText, Text: answer}}}, nil
}

// names reports "Ana Schmidt" and "Hauptstraße 5, 10115 Berlin" where
// they occur, plus an invented name that must be ignored.
func names(text string) (string, error) {
	var es []string
	if strings.Contains(text, "Ana Schmidt") {
		es = append(es, `{"kind":"person_name","text":"Ana Schmidt"}`)
	}
	if strings.Contains(text, "Hauptstraße 5") {
		es = append(es, `{"kind":"address","text":"Hauptstraße 5, 10115 Berlin"}`)
	}
	es = append(es, `{"kind":"person_name","text":"Invented Person"}`, `{"kind":"iban","text":"Ana"}`)
	return "```json\n{\"entities\":[" + strings.Join(es, ",") + "]}\n```", nil
}

var ctxRules = config.GuardRules{"pii_contextual": {"provider": "openai", "model": "gpt-4o-mini", "roles": []any{"user", "assistant"}}}

func ctxInspect(t *testing.T, rules config.GuardRules, model guard.LLM, body string) guard.Result {
	t.Helper()
	s, err := guard.Build(rules)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Inspect([]byte(body), &guard.Request{LLM: model, Ctx: context.Background()})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestContextualMasks(t *testing.T) {
	answers = newEntityCache(20000) // count calls from an empty cache
	m := &fakeLLM{reply: names}
	body := `{"messages":[{"role":"user","content":"Write to Ana Schmidt, Hauptstraße 5, 10115 Berlin."},` +
		`{"role":"assistant","content":"Sure — a letter to Ana Schmidt."},{"role":"user","content":"Short."},` +
		`{"role":"system","content":"Ana Schmidt is the support agent."}]}`
	res := ctxInspect(t, ctxRules, m, body)
	want := `{"messages":[{"role":"user","content":"Write to [PERSON_NAME], [ADDRESS]."},` +
		`{"role":"assistant","content":"Sure — a letter to [PERSON_NAME]."},{"role":"user","content":"Short."},` +
		`{"role":"system","content":"Ana Schmidt is the support agent."}]}`
	if string(res.Body) != want {
		t.Errorf("body %s", res.Body)
	}
	// Two texts long enough, two calls; "Short." is under min_chars.
	if m.calls.Load() != 2 || res.Summary() != "pii_contextual: masked address; pii_contextual: masked person_name×2" {
		t.Errorf("calls %d, %s", m.calls.Load(), res.Summary())
	}
	req := m.seen[0]
	if !strings.Contains(req.Messages[0].Parts[0].Text, "Write to") {
		req = m.seen[1]
	}
	if !strings.Contains(req.System, "- address: postal addresses") || !req.Format.JSON ||
		*req.Temperature != 0 || !strings.Contains(req.Messages[0].Parts[0].Text, "<<<\nWrite to Ana") {
		t.Errorf("request %+v", req)
	}
	// The next turn repeats the history: answered from the cache, only
	// the new message is asked about.
	s, _ := guard.Build(ctxRules)
	_, _ = s.Inspect([]byte(body), &guard.Request{LLM: m})
	if m.calls.Load() != 2 {
		t.Errorf("history re-checked: %d calls", m.calls.Load())
	}
	next := strings.Replace(body, `"Short."`, `"And add Ana Schmidt to the CC list."`, 1)
	res, _ = s.Inspect([]byte(next), &guard.Request{LLM: m})
	if m.calls.Load() != 3 || !strings.Contains(string(res.Body), "And add [PERSON_NAME] to the CC") {
		t.Errorf("new message: %d calls %s", m.calls.Load(), res.Body)
	}
}

func TestContextualFailures(t *testing.T) {
	down := &fakeLLM{reply: func(string) (string, error) { return "", errors.New("provider openai answered 503") }}
	msg := `{"messages":[{"role":"user","content":"Write to Ana Schmidt today please."}]}`
	// allow: passes unmasked and logs.
	res := ctxInspect(t, ctxRules, down, msg)
	if res.Blocked != nil || res.Rewritten || res.Summary() != "pii_contextual: logged unavailable" {
		t.Errorf("allow: %+v", res)
	}
	block := config.GuardRules{"pii_contextual": {"provider": "openai", "model": "gpt-4o-mini", "on_error": "block"}}
	res = ctxInspect(t, block, down, msg)
	if res.Blocked == nil || res.Message != "Request blocked: personal data couldn't be checked (provider openai answered 503)." {
		t.Errorf("block: %+v", res)
	}
	if res := ctxInspect(t, block, nil, msg); res.Blocked == nil || !strings.Contains(res.Message, "no model available") {
		t.Errorf("no model: %+v", res)
	}
	prose := &fakeLLM{reply: func(string) (string, error) { return "I found no personal data.", nil }}
	if res := ctxInspect(t, block, prose, msg); res.Blocked == nil || !strings.Contains(res.Message, "not JSON") {
		t.Errorf("prose: %+v", res)
	}
	broken := &fakeLLM{reply: func(string) (string, error) { return `{"entities": [}`, nil }}
	if res := ctxInspect(t, block, broken, msg); res.Blocked == nil || !strings.Contains(res.Message, "not JSON") {
		t.Errorf("broken JSON: %+v", res)
	}
	// Too many new texts for max_calls.
	many := config.GuardRules{"pii_contextual": {"provider": "openai", "model": "gpt-4o-mini", "max_calls": 1, "chunk_chars": 500}}
	long := `{"messages":[{"role":"user","content":"` + strings.Repeat("Ana Schmidt wrote this line.\n", 40) + `"}]}`
	if res := ctxInspect(t, many, &fakeLLM{reply: names}, long); res.Summary() != "pii_contextual: logged too_much_content" {
		t.Errorf("max_calls: %s", res.Summary())
	}
}

func TestContextualSettings(t *testing.T) {
	bad := map[string]map[string]any{
		"provider and model are required": {"model": "m"},
		"on_error must be allow or block": {"provider": "p", "model": "m", "on_error": "maybe"},
		"chunk_chars ≥ 500":               {"provider": "p", "model": "m", "chunk_chars": 10},
		`unknown kind "iban"`:             {"provider": "p", "model": "m", "kinds": []any{"iban"}},
		"custom[0]: kind":                 {"provider": "p", "model": "m", "custom": []any{map[string]any{"kind": "Patient ID", "description": "x"}}},
		"no kinds left":                   {"provider": "p", "model": "m", "kinds": []any{}},
	}
	for want, s := range bad {
		if _, err := newContextual(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	impl, err := newContextual(map[string]any{"provider": "openai", "model": "m", "kinds": []any{"date_of_birth"},
		"custom": []any{map[string]any{"kind": "patient_id", "description": "hospital patient numbers like P-12345"}}})
	if err != nil {
		t.Fatal(err)
	}
	c := impl.(*contextual)
	if c.Provider() != "openai" || len(c.kinds) != 2 || !strings.Contains(c.prompt, "- patient_id: hospital patient numbers") ||
		strings.Contains(c.prompt, "person_name:") {
		t.Errorf("%+v\n%s", c.kinds, c.prompt)
	}
	if newEntityCache(0).put([32]byte{1}, nil); func() bool { _, ok := newEntityCache(0).get([32]byte{1}); return ok }() {
		t.Error("a zero-size cache must not cache")
	}
	s, _ := guard.Build(config.GuardRules{"pii_contextual": {"provider": "openai", "model": "m"}, "pii": {}})
	if got := s.Providers(); len(got) != 1 || got[0] != "openai" {
		t.Errorf("providers %v", got)
	}
}

func TestEntityHelpers(t *testing.T) {
	d := &entities{}
	d.add([]entity{{"person_name", "Ana"}, {"person_name", "Ana"}, {"person_name", "Jo"}})
	var got []string
	text := "Ana, Banana, Ana's, Anaconda, Jo-Jo, Joe"
	d.Detect(text, func(m guard.Match) { got = append(got, fmt.Sprintf("%s@%d", text[m.Start:m.End], m.Start)) })
	// Not inside Banana, Anaconda or Joe; Ana's and Jo-Jo count.
	if len(d.list) != 2 || strings.Join(got, " ") != "Ana@0 Ana@13 Jo@30 Jo@33" {
		t.Errorf("%v %q", d.list, got)
	}
	parts := chunks(strings.Repeat("line one\n", 200), 600)
	if len(parts) != 4 || !strings.HasSuffix(parts[0], "\n") || strings.Join(parts, "") != strings.Repeat("line one\n", 200) {
		t.Errorf("chunks: %d", len(parts))
	}
	runes := chunks(strings.Repeat("ä", 400), 501) // no line ends: cut between runes
	if len(runes) != 2 || runes[0] != strings.Repeat("ä", 250) {
		t.Errorf("rune chunks %d %d", len(runes), len(runes[0]))
	}
	cache := newEntityCache(2)
	for i := byte(1); i <= 3; i++ {
		cache.put([32]byte{i}, []entity{{"k", string('a' + rune(i))}})
	}
	cache.put([32]byte{3}, nil)
	if _, ok := cache.get([32]byte{1}); ok {
		t.Error("oldest entry must be evicted")
	}
	if es, ok := cache.get([32]byte{3}); !ok || es[0].Text != "d" {
		t.Error("re-put must keep the entry")
	}
}
