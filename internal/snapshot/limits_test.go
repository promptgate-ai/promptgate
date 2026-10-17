// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func limitsSnapshot(t *testing.T, ls config.Limits) (*Snapshot, error) {
	t.Helper()
	cfg := config.Default()
	cfg.Models = map[string]config.Model{"fast": {Provider: "groq", Model: "llama"}}
	cfg.Limits = ls
	return Build(cfg, catalog.Builtin(), func(string) string { return "" })
}

func TestLimits(t *testing.T) {
	perMin := config.Rate{N: 60, Per: time.Minute}
	s, err := limitsSnapshot(t, config.Limits{
		Keys:      map[string]config.Limit{"*": {Requests: perMin}, "ci": {Requests: perMin, Burst: 5}, "not-yet": {Requests: perMin}},
		Providers: map[string]config.Limit{"openai": {Requests: config.Rate{N: 10, Per: time.Second}}},
		Models:    map[string]config.Limit{"fast": {Requests: perMin}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := s.Limits.Keys.For("ci"); !ok || r.Burst != 5 || r.Rate != 1 || r.Text != "60/m" {
		t.Errorf("ci = %+v", r)
	}
	if r, ok := s.Limits.Keys.For("anyone"); !ok || r.Burst != 60 {
		t.Errorf("* = %+v %v", r, ok)
	}
	if _, ok := s.Limits.Providers.For("groq"); ok {
		t.Error("groq has no limit")
	}
	if r, _ := s.Limits.Providers.For("openai"); r.Rate != 10 || s.Limits.Empty {
		t.Errorf("openai = %+v", r)
	}
	if s, _ := limitsSnapshot(t, config.Limits{}); !s.Limits.Empty {
		t.Error("no limits must be Empty")
	}
}

func TestLimitsUnknownNames(t *testing.T) {
	r := config.Limit{Requests: config.Rate{N: 1, Per: time.Second}}
	for name, ls := range map[string]config.Limits{
		"no such provider": {Providers: map[string]config.Limit{"nope": r}},
		"no such model":    {Models: map[string]config.Limit{"slow": r}},
	} {
		if _, err := limitsSnapshot(t, ls); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
