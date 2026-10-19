// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// prep finds the words its texts start with; "fail" in any text fails.
type prep struct{ block bool }

func (p prep) Provider() string { return "llm" }

func (p prep) Prepare(texts []string, r *Request) (Detector, *Failure) {
	for _, t := range texts {
		if strings.Contains(t, "fail") {
			return nil, &Failure{Kind: "unavailable", Message: "Request blocked: no model.", Block: p.block}
		}
	}
	words := make([]string, len(texts))
	for i, t := range texts {
		words[i], _, _ = strings.Cut(t, " ")
	}
	return find{word: strings.Join(words, ""), kind: "first"}, nil
}

func init() {
	Register(Spec{Name: "t_prep", Order: 60, Actions: []Action{Mask, Block, Log}, Roles: []string{RoleUser},
		New: func(s map[string]any) (any, error) { return prep{block: s["strict"] == true}, nil }})
}

func TestPreparers(t *testing.T) {
	s := mustBuild(t, config.GuardRules{"t_prep": {}})
	if p := s.Providers(); len(p) != 1 || p[0] != "llm" || (*Set)(nil).Providers() != nil {
		t.Errorf("providers %v", p)
	}
	// It sees the user's texts only, all at once, before the scan.
	res, err := s.Inspect([]byte(`{"messages":[{"role":"user","content":"ab cd"},{"role":"assistant","content":"x"},{"role":"user","content":"ab"}]}`), &Request{})
	if err != nil || string(res.Body) != `{"messages":[{"role":"user","content":"ab cd"},{"role":"assistant","content":"x"},{"role":"user","content":"ab"}]}` {
		t.Errorf("%s %v", res.Body, err) // "abab" occurs nowhere
	}
	res, _ = s.Inspect([]byte(`{"messages":[{"role":"user","content":"ab"},{"role":"user","content":"cd abcd"}]}`), &Request{})
	if string(res.Body) != `{"messages":[{"role":"user","content":"ab"},{"role":"user","content":"cd [FIRST]"}]}` {
		t.Errorf("prepared detector: %s", res.Body)
	}
	// A failure passes and is logged, or blocks.
	res, _ = s.Inspect([]byte(`{"messages":[{"role":"user","content":"fail"}]}`), &Request{})
	if res.Blocked != nil || res.Summary() != "t_prep: logged unavailable" {
		t.Errorf("logged failure: %+v", res)
	}
	strict := mustBuild(t, config.GuardRules{"t_prep": {"strict": true}})
	res, _ = strict.Inspect([]byte(`{"messages":[{"role":"user","content":"fail"}]}`), &Request{})
	if res.Blocked == nil || res.Message != "Request blocked: no model." {
		t.Errorf("blocking failure: %+v", res)
	}
	if _, err := strict.Inspect([]byte(`{"messages":`), &Request{}); err == nil {
		t.Error("broken JSON must fail before preparing")
	}
}
