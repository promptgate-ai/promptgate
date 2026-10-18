// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

func inspect(t *testing.T, rules config.GuardRules, body string) guard.Result {
	t.Helper()
	s, err := guard.Build(rules)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Inspect([]byte(body), &guard.Request{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func user(text string) string {
	return `{"messages":[{"role":"user","content":` + quote(text) + `}]}`
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"` }

func TestLengthSettings(t *testing.T) {
	bad := map[string]config.GuardRule{
		"set max_chars, min_chars or both":    {},
		"must not be negative":                {"max_chars": -1},
		"min_chars must not exceed max_chars": {"min_chars": 10, "max_chars": 5},
		"field max not found":                 {"max": 5},
	}
	for want, rule := range bad {
		if _, err := guard.Build(config.GuardRules{"length": rule}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	if _, err := guard.Build(config.GuardRules{"length": {"action": "mask", "max_chars": 5}}); err == nil {
		t.Error("length can't mask")
	}
}

func TestLength(t *testing.T) {
	rules := config.GuardRules{"length": {"max_chars": 10, "min_chars": 3}}
	if res := inspect(t, rules, user("ä")); res.Blocked == nil ||
		res.Message != "Request blocked: input too short (1 characters, min 3)." {
		t.Errorf("short: %+v", res)
	}
	// Characters, not bytes, across every content string.
	if res := inspect(t, rules, `{"system":"äöü","messages":[{"role":"user","content":"ääääää"}]}`); res.Blocked != nil {
		t.Errorf("9 characters fit: %+v", res)
	}
	if res := inspect(t, rules, user("12345678901")); res.Blocked == nil || res.Blocked.Kind != "too_long" ||
		res.Message != "Request blocked: input too long (11 characters, max 10)." {
		t.Errorf("long: %+v", res)
	}
	only := config.GuardRules{"length": {"max_chars": 5, "action": "log"}}
	if res := inspect(t, only, user("123456")); res.Blocked != nil || res.Summary() != "length: logged too_long" {
		t.Errorf("log: %+v", res)
	}
}

func TestKeywordsSettings(t *testing.T) {
	for _, rule := range []config.GuardRule{{}, {"words": []any{" ", ""}}, {"words": "x"}} {
		if _, err := guard.Build(config.GuardRules{"keywords": rule}); err == nil {
			t.Errorf("%v: want error", rule)
		}
	}
}

func TestKeywords(t *testing.T) {
	block := config.GuardRules{"keywords": {"words": []any{"ass", "Project Falcon", "straße"}}}
	for text, blocked := range map[string]bool{
		"a class act":                false, // whole words by default
		"you ass!":                   true,
		"ASS":                        true,
		"about project falcon today": true,
		"projects falcon":            false,
		"die Hauptstraße":            false, // a letter before it, even non-ASCII
		"die straße.":                true,
		"STRASSE":                    false, // no case folding beyond (?i)
		"straßen":                    false,
		"under_ass":                  false, // underscore joins words
	} {
		if res := inspect(t, block, user(text)); (res.Blocked != nil) != blocked {
			t.Errorf("%q: blocked=%v", text, res.Blocked != nil)
		}
	}
	res := inspect(t, block, user("you ass"))
	if res.Message != "Request blocked by guardrail keywords: keyword detected." || strings.Contains(res.Message, "ass") {
		t.Errorf("the matched word must not be revealed: %q", res.Message)
	}

	sub := config.GuardRules{"keywords": {"words": []any{"ass"}, "whole_words": false}}
	if res := inspect(t, sub, user("a class act")); res.Blocked == nil {
		t.Error("whole_words: false matches inside words")
	}
	cs := config.GuardRules{"keywords": {"words": []any{"Secret"}, "case_sensitive": true}}
	if res := inspect(t, cs, user("a secret")); res.Blocked != nil {
		t.Error("case_sensitive must not match other case")
	}
	if res := inspect(t, cs, user("a Secret")); res.Blocked == nil {
		t.Error("case_sensitive matches exact case")
	}

	// Longest phrase first, masked as [KEYWORD]; only user content by default.
	mask := config.GuardRules{"keywords": {"words": []any{"credit", "credit card"}, "action": "mask"}}
	res = inspect(t, mask, `{"system":"credit","messages":[{"role":"user","content":"my credit card and credit"}]}`)
	if string(res.Body) != `{"system":"credit","messages":[{"role":"user","content":"my [KEYWORD] and [KEYWORD]"}]}` ||
		res.Summary() != "keywords: masked keyword×2" {
		t.Errorf("mask: %s %q", res.Body, res.Summary())
	}
	// Special characters are literal.
	lit := config.GuardRules{"keywords": {"words": []any{"a.b"}, "whole_words": false}}
	if res := inspect(t, lit, user("axb")); res.Blocked != nil {
		t.Error("regexp metacharacters must be quoted")
	}
}

func TestBoundary(t *testing.T) {
	for _, c := range []struct {
		s     string
		i     int
		start bool
		want  bool
	}{{"ab", 0, true, true}, {"ab", 2, false, true}, {"äb", 2, true, false}, {"a b", 2, true, true}, {"a1", 1, false, false}} {
		if got := boundary(c.s, c.i, c.start); got != c.want {
			t.Errorf("boundary(%q,%d,%v)=%v", c.s, c.i, c.start, got)
		}
	}
}

// Text that can't be lowercased in place (İ grows) takes the regexp path
// with the same results.
func TestKeywordsUnfoldableText(t *testing.T) {
	impl, err := newKeywords(map[string]any{"words": []any{"istanbul trip", "class"}})
	if err != nil {
		t.Fatal(err)
	}
	k := impl.(*keywords)
	var got []guard.Match
	k.Detect("İ: Istanbul TRIP, subclass", func(m guard.Match) { got = append(got, m) })
	if len(got) != 1 || got[0].Kind != "keyword" || got[0].Start != 4 || got[0].End != 17 {
		t.Errorf("matches = %+v", got)
	}
}
