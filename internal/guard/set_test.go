// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// find is a test detector reporting every occurrence of word as kind.
type find struct {
	word, kind string
	calls      *atomic.Int32
}

func (f find) Detect(text string, emit func(Match)) {
	if f.calls != nil {
		f.calls.Add(1)
	}
	for i := 0; ; {
		j := strings.Index(text[i:], f.word)
		if j < 0 {
			return
		}
		emit(Match{Kind: f.kind, Start: i + j, End: i + j + len(f.word)})
		i += j + len(f.word)
	}
}

type pre struct{}

func (pre) Precheck(r *Request) (string, string) {
	if r.Key == "bad" {
		return "denied_key", "Key not allowed."
	}
	return "", ""
}

type size struct{}

func (size) CheckSize(chars int) (string, string) {
	if chars > 10 {
		return "too_long", ""
	}
	return "", ""
}

var calls atomic.Int32

func init() {
	all := []Action{Block, Mask, Log}
	Register(Spec{Name: "t_email", Order: 30, Actions: []Action{Mask, Block, Log},
		New: func(map[string]any) (any, error) { return find{word: "a@b.c", kind: "email"}, nil }})
	Register(Spec{Name: "t_at", Order: 40, Actions: all,
		New: func(map[string]any) (any, error) { return find{word: "@b", kind: "at", calls: &calls}, nil }})
	Register(Spec{Name: "t_user", Order: 50, Actions: []Action{Log, Block}, Roles: []string{RoleUser},
		New: func(map[string]any) (any, error) { return find{word: "x", kind: "x"}, nil }})
	Register(Spec{Name: "t_pre", Order: 0, Actions: []Action{Block, Log},
		New: func(map[string]any) (any, error) { return pre{}, nil }})
	Register(Spec{Name: "t_size", Order: 10, Actions: []Action{Block},
		New: func(map[string]any) (any, error) { return size{}, nil }})
	Register(Spec{Name: "t_fail", Actions: all,
		New: func(map[string]any) (any, error) { return nil, errors.New("bad settings") }})
	Register(Spec{Name: "t_none", Actions: all,
		New: func(map[string]any) (any, error) { return 42, nil }})
}

func mustBuild(t *testing.T, rules config.GuardRules) *Set {
	t.Helper()
	s, err := Build(rules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBuildErrors(t *testing.T) {
	cases := map[string]config.GuardRules{
		"unknown guardrail (available: ":             {"nope": {}},
		"enabled must be true or false":              {"t_at": {"enabled": "yes"}},
		"action drop is not one of block, mask, log": {"t_at": {"action": "drop"}},
		"roles must be a list":                       {"t_at": {"roles": []any{}}},
		"role robot is not one of":                   {"t_at": {"roles": []any{"robot"}}},
		"guard implements no check":                  {"t_none": {}},
	}
	for want, rules := range cases {
		if _, err := Build(rules); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	if !strings.Contains(strings.Join(Names(), ","), "t_at") {
		t.Error("Names misses registered guards")
	}
}

func TestBuildOrderAndDisabled(t *testing.T) {
	s := mustBuild(t, config.GuardRules{"t_at": {}, "t_email": {"action": "block"}, "t_pre": {}, "t_user": {"enabled": false}})
	var names []string
	for _, g := range s.Guards() {
		names = append(names, g.Name+"/"+string(g.Action))
	}
	if strings.Join(names, " ") != "t_pre/block t_email/block t_at/block" {
		t.Errorf("order: %v", names)
	}
	if s := mustBuild(t, config.GuardRules{"t_at": {"enabled": false}}); s != nil || s.Guards() != nil {
		t.Error("all disabled must give a nil set")
	}
}

func TestInspectNilAndPrecheck(t *testing.T) {
	var s *Set
	if res, err := s.Inspect([]byte(`{}`), &Request{}); err != nil || string(res.Body) != `{}` || res.Blocked != nil {
		t.Fatal("nil set must pass through")
	}
	s = mustBuild(t, config.GuardRules{"t_pre": {}})
	res, _ := s.Inspect([]byte(`not json`), &Request{Key: "bad"})
	if res.Blocked == nil || res.Message != "Key not allowed." || res.Summary() != "t_pre: blocked denied_key" {
		t.Errorf("precheck: %+v", res)
	}
	// Only request checks: the body isn't walked, so even bad JSON passes.
	if res, err := s.Inspect([]byte(`not json`), &Request{Key: "ok"}); err != nil || res.Blocked != nil {
		t.Errorf("no content guard: %+v %v", res, err)
	}
	s = mustBuild(t, config.GuardRules{"t_pre": {"action": "log"}})
	if res, _ := s.Inspect(nil, &Request{Key: "bad"}); res.Blocked != nil || len(res.Findings) != 1 {
		t.Errorf("logged precheck: %+v", res)
	}
}

func TestInspectBlockStops(t *testing.T) {
	calls.Store(0)
	s := mustBuild(t, config.GuardRules{"t_at": {"action": "block"}})
	res, err := s.Inspect([]byte(`{"messages":[{"content":"x @b y"},{"content":"z"},{"content":"w"}]}`), &Request{})
	if err != nil || res.Blocked == nil || res.Blocked.Kind != "at" || calls.Load() != 1 || res.Rewritten {
		t.Fatalf("%+v %v calls=%d", res, err, calls.Load())
	}
	if res.Message != "Request blocked by guardrail t_at: at detected." {
		t.Errorf("message %q", res.Message)
	}
}

func TestInspectMaskLogAndRoles(t *testing.T) {
	s := mustBuild(t, config.GuardRules{"t_email": {}, "t_at": {"action": "log"}, "t_user": {}})
	doc := `{"system":"x a@b.c","messages":[{"role":"user","content":"mail a@b.c and a@b.c, x"}]}`
	res, err := s.Inspect([]byte(doc), &Request{})
	if err != nil || res.Blocked != nil || !res.Rewritten {
		t.Fatalf("%+v %v", res, err)
	}
	want := `{"system":"x [EMAIL]","messages":[{"role":"user","content":"mail [EMAIL] and [EMAIL], x"}]}`
	if string(res.Body) != want {
		t.Errorf("body %s", res.Body)
	}
	// Three emails across two strings; t_at logged the same spots; t_user
	// reads user content only, so the system "x" isn't counted.
	if got := res.Summary(); got != "t_email: masked email×3; t_at: logged at×3; t_user: logged x" {
		t.Errorf("summary %q", got)
	}
	// Overlap: the earlier guard's mask wins.
	s = mustBuild(t, config.GuardRules{"t_email": {}, "t_at": {"action": "mask"}})
	res, _ = s.Inspect([]byte(`{"a":"to a@b.c"}`), &Request{})
	if string(res.Body) != `{"a":"to [EMAIL]"}` {
		t.Errorf("overlap %s", res.Body)
	}
	if got := mask("abc", []Match{{Kind: "k", Start: 2, End: 9}, {Kind: "k", Start: 1, End: 1}}); got != "abc" {
		t.Errorf("out-of-range and empty matches must be ignored: %q", got)
	}
	// A match reaching past an earlier one is covered up to its end:
	// no tail of it shows.
	if got := mask("0123456789", []Match{{Kind: "a", Start: 1, End: 4}, {Kind: "b", Start: 3, End: 7}}); got != "0[A]789" {
		t.Errorf("overlap tail: %q", got)
	}
}

func TestInspectSizeAndErrors(t *testing.T) {
	s := mustBuild(t, config.GuardRules{"t_size": {}, "t_email": {}})
	r := &Request{}
	res, _ := s.Inspect([]byte(`{"a":"äöü","b":"a@b.c"}`), r)
	if r.Chars != 8 || res.Blocked != nil || !res.Rewritten {
		t.Errorf("chars=%d %+v", r.Chars, res)
	}
	orig := []byte(`{"a":"a@b.c and more text"}`)
	res, _ = s.Inspect(orig, &Request{})
	if res.Blocked == nil || res.Blocked.Kind != "too_long" || res.Rewritten || string(res.Body) != string(orig) ||
		res.Message != "Request blocked by guardrail t_size: too long detected." {
		t.Errorf("size block must forward nothing masked: %+v", res)
	}
	if _, err := s.Inspect([]byte(`{"a":`), &Request{}); err == nil {
		t.Error("invalid JSON must fail")
	}
	if res, err := s.Inspect(nil, &Request{}); err != nil || res.Body != nil {
		t.Error("empty body passes")
	}
}

func TestDecode(t *testing.T) {
	var v struct {
		N int      `yaml:"n"`
		L []string `yaml:"l"`
	}
	if err := Decode(nil, &v); err != nil {
		t.Fatal(err)
	}
	if err := Decode(map[string]any{"n": 3, "l": []any{"a"}}, &v); err != nil || v.N != 3 || v.L[0] != "a" {
		t.Errorf("%+v %v", v, err)
	}
	if err := Decode(map[string]any{"nn": 1}, &v); err == nil || !strings.Contains(err.Error(), "field nn not found") {
		t.Errorf("unknown field: %v", err)
	}
	if err := Decode(map[string]any{"n": "many"}, &v); err == nil || !strings.Contains(err.Error(), "cannot unmarshal") {
		t.Errorf("type error: %v", err)
	}
}
