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
