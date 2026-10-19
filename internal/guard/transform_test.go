// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// trim removes every "~" and counts the strings it has seen in Memo.
type trim struct{}

func (trim) Transform(text string, r *Request) (string, []Cut) {
	n := r.Memo("trim", func() any { return new(int) }).(*int)
	*n++
	out := strings.ReplaceAll(text, "~", "")
	if out == text {
		return text, nil
	}
	return out, []Cut{{Kind: "tilde", Bytes: len(text) - len(out)}}
}

func init() {
	Register(Spec{Name: "t_trim", Order: 5, Actions: []Action{Apply, Log},
		New: func(map[string]any) (any, error) { return trim{}, nil }})
}

func TestTransformers(t *testing.T) {
	doc := `{"messages":[{"role":"user","content":"a~@b.c ~~"},{"role":"tool","content":"` + strings.Repeat("~", 1500) + `x"}]}`
	s := mustBuild(t, config.GuardRules{"t_trim": {}, "t_email": {}, "t_size": {}})
	r := &Request{}
	res, err := s.Inspect([]byte(doc), r)
	// Detectors see the trimmed text: "a@b.c" is found and masked; the
	// size check counts what is left (10 characters: no block).
	if err != nil || res.Blocked != nil || string(res.Body) != `{"messages":[{"role":"user","content":"[EMAIL] "},{"role":"tool","content":"x"}]}` {
		t.Fatalf("%+v %v", res, err)
	}
	if res.Saved != 1503 || res.DrySaved != 0 || *r.Memo("trim", nil).(*int) != 2 ||
		res.Summary() != "t_trim: trimmed tilde×2 (1.5 KB); t_email: masked email" {
		t.Errorf("saved %d memo %d %q", res.Saved, *r.Memo("trim", nil).(*int), res.Summary())
	}
	// Log is a dry run: nothing changes, the saving is reported.
	s = mustBuild(t, config.GuardRules{"t_trim": {"action": "log"}})
	res, _ = s.Inspect([]byte(doc), &Request{})
	if res.Rewritten || res.DrySaved != 1503 || res.Saved != 0 || res.Summary() != "t_trim: logged tilde×2 (1.5 KB)" {
		t.Errorf("dry run: %+v", res)
	}
	for n, want := range map[int]string{12: "12 B", 47_100: "47.1 KB", 3_200_000: "3.2 MB"} {
		if got := sizeText(n); got != want {
			t.Errorf("sizeText(%d) = %q", n, got)
		}
	}
}
