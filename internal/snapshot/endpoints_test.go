// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func TestBuildEndpoints(t *testing.T) {
	build := func(eps map[string]config.Endpoint) (*Snapshot, error) {
		cfg := config.Default()
		cfg.Models = map[string]config.Model{"fast": {Provider: "openai", Model: "gpt-4o-mini"}}
		cfg.Endpoints = eps
		return Build(cfg, catalog.Builtin(), func(string) string { return "" })
	}
	s, err := build(map[string]config.Endpoint{
		"a": {Model: "fast"}, "b": {Model: "promptgate:fast"}, "c": {Model: "anthropic:claude-haiku-4-5"},
	})
	if err != nil || s.Endpoints.Len() != 3 {
		t.Fatalf("%v %+v", err, s)
	}
	if _, err := build(map[string]config.Endpoint{"a": {Model: "promptgate:slow"}}); err == nil ||
		!strings.Contains(err.Error(), `endpoints.a: model: unknown alias "slow"`) {
		t.Errorf("unknown alias: %v", err)
	}
	if _, err := build(map[string]config.Endpoint{"a": {Model: "m", Template: "{{ x }}"}}); err == nil {
		t.Error("a broken template must fail the snapshot")
	}
}

func TestEndpointScopesNameEndpoints(t *testing.T) {
	cfg := config.Default()
	cfg.Endpoints = map[string]config.Endpoint{"e": {Model: "m"}}
	cfg.Limits.Endpoints = map[string]config.Limit{"e": {Requests: config.Rate{N: 1, Per: 1e9}}, "*": {Requests: config.Rate{N: 2, Per: 1e9}}}
	cfg.Budgets.Endpoints = map[string]config.Budget{"e": {DailyUSD: 1}}
	s, err := Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := s.Limits.Endpoints.For("e"); !ok || r.Text != "1/s" || s.Limits.Empty {
		t.Errorf("limit for e: %+v", r)
	}
	if r, ok := s.Limits.Endpoints.For("other"); !ok || r.Text != "2/s" {
		t.Errorf("\"*\": %+v", r)
	}
	if b, ok := s.Budgets.Endpoints.For("e"); !ok || b.DailyUSD != 1 {
		t.Errorf("budget: %+v", b)
	}
	cfg.Limits.Endpoints = map[string]config.Limit{"nope": {Requests: config.Rate{N: 1, Per: 1e9}}}
	if _, err := Build(cfg, catalog.Builtin(), func(string) string { return "" }); err == nil ||
		!strings.Contains(err.Error(), "limits.endpoints.nope: no such endpoint") {
		t.Errorf("unknown endpoint: %v", err)
	}
}
