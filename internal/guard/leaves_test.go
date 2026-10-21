// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestWalkLeaves(t *testing.T) {
	doc := []byte(`{"url":"a@b.c","n":1,"list":["a@b.c",true,null,{"deep":"x a@b.c"}],"_meta":{"k":"a@b.c"},"role":"system","a@b.c":"key"}`)
	var seen []string
	out, err := walkLeaves(doc, map[string]bool{"_meta": true}, func(s string) (string, bool) {
		seen = append(seen, s)
		return strings.ReplaceAll(s, "a@b.c", "[E]"), strings.Contains(s, "a@b.c")
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"url":"[E]","n":1,"list":["[E]",true,null,{"deep":"x [E]"}],"_meta":{"k":"a@b.c"},"role":"system","a@b.c":"key"}`
	if string(out) != want {
		t.Errorf("out = %s", out)
	}
	if strings.Join(seen, "|") != "a@b.c|a@b.c|x a@b.c|system|key" {
		t.Errorf("seen = %q (names and skipped members are not content)", seen)
	}
	same, _ := walkLeaves(doc, nil, func(string) (string, bool) { return "", false })
	if &same[0] != &doc[0] {
		t.Error("an untouched document is not copied")
	}
	first, _ := walkLeaves([]byte(`"a@b.c"`), nil, func(string) (string, bool) { return "x\n\"", true })
	if string(first) != `"x\n\""` {
		t.Errorf("a replaced top-level string: %s", first)
	}
	for _, bad := range []string{`{"a":`, `{"a":1}}`, `[1,]`, ``, `{"a" 1}`} {
		if _, err := walkLeaves([]byte(bad), nil, func(string) (string, bool) { return "", false }); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

func TestInspectValue(t *testing.T) {
	s := mustBuild(t, config.GuardRules{"t_email": {"action": "redact"}, "t_user": {"action": "block"}, "t_pre": {}})
	args := []byte(`{"to":"a@b.c","data":"see a@b.c"}`)
	res, err := s.InspectValue(args, ValueOptions{Role: RoleAssistant, Request: true}, &Request{})
	if err != nil || !res.Rewritten || strings.Contains(string(res.Body), "a@b.c") || len(res.Vault.Pairs()) != 1 {
		t.Errorf("args: %s %+v %v", res.Body, res.Findings, err)
	}
	// t_user reads user content only; tool results are role tool.
	res, _ = s.InspectValue([]byte(`{"content":[{"type":"text","text":"x"}]}`), ValueOptions{Role: RoleTool}, &Request{})
	if res.Blocked != nil {
		t.Errorf("a user-only guard blocked a tool result: %+v", res.Blocked)
	}
	res, _ = s.InspectValue([]byte(`{"q":"x"}`), ValueOptions{Role: RoleUser}, &Request{})
	if res.Blocked == nil || res.Blocked.Guard != "t_user" {
		t.Errorf("user content: %+v", res)
	}
	// Request guards run for what the agent sends, not for results.
	if res, _ := s.InspectValue([]byte(`{}`), ValueOptions{Role: RoleTool}, &Request{Key: "bad"}); res.Blocked != nil {
		t.Error("prechecks don't apply to results")
	}
	if res, _ := s.InspectValue([]byte(`{}`), ValueOptions{Role: RoleAssistant, Request: true}, &Request{Key: "bad"}); res.Blocked == nil {
		t.Error("prechecks apply to the agent's arguments")
	}
	sized := mustBuild(t, config.GuardRules{"t_size": {}})
	long := []byte(`{"t":"0123456789ab"}`)
	if res, _ := sized.InspectValue(long, ValueOptions{Role: RoleTool}, &Request{}); res.Blocked != nil {
		t.Error("size limits don't apply to results")
	}
	if res, _ := sized.InspectValue(long, ValueOptions{Role: RoleAssistant, Request: true}, &Request{}); res.Blocked == nil {
		t.Error("size limits apply to arguments")
	}
	skip := ValueOptions{Role: RoleTool, Skip: map[string]bool{"data": true}}
	if res, _ := s.InspectValue([]byte(`{"data":"a@b.c"}`), skip, &Request{}); res.Rewritten {
		t.Error("skipped members are not read")
	}
	var none *Set
	if res, err := none.InspectValue(args, skip, &Request{}); err != nil || string(res.Body) != string(args) {
		t.Error("a nil set changes nothing")
	}
}

func FuzzWalkLeaves(f *testing.F) {
	for _, s := range []string{`{"a":["b",1,{"c":"d"}]}`, `"x"`, `[{"_meta":{"a":"b"}},"é"]`, `{"a":"\ud800"}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		out, err := walkLeaves(doc, map[string]bool{"_meta": true}, func(s string) (string, bool) { return s + "!", true })
		if err != nil {
			return
		}
		if !jsontext.Value(out).IsValid(jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)) {
			t.Fatalf("%q became invalid JSON %q", doc, out)
		}
	})
}
