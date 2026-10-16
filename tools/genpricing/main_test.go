// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	"testing"
)

func TestConvertAndRender(t *testing.T) {
	raw := []byte(`{
		"sample_spec": {"mode": "chat"},
		"gpt-4o-mini": {"litellm_provider":"openai","mode":"chat","input_cost_per_token":1.5e-07,"output_cost_per_token":6e-07,"cache_read_input_token_cost":7.5e-08},
		"groq/llama-3.3-70b": {"litellm_provider":"groq","mode":"chat","input_cost_per_token":5.9e-07,"output_cost_per_token":7.9e-07},
		"together_ai/meta/llama": {"litellm_provider":"together_ai","mode":"chat","input_cost_per_token":1e-07,"output_cost_per_token":1e-07},
		"dall-e-3": {"litellm_provider":"openai","mode":"image_generation","input_cost_per_token":1},
		"bedrock/x": {"litellm_provider":"bedrock","mode":"chat","input_cost_per_token":1},
		"free-model": {"litellm_provider":"openai","mode":"chat"}
	}`)
	tab, err := convert(raw, "2026-10-16")
	if err != nil {
		t.Fatal(err)
	}
	if got := tab.Models["openai"]["gpt-4o-mini"]; got != [4]float64{0.15, 0.6, 0.075, 0} {
		t.Errorf("gpt-4o-mini = %v", got)
	}
	if _, ok := tab.Models["groq"]["llama-3.3-70b"]; !ok {
		t.Error("provider prefix must be stripped")
	}
	if _, ok := tab.Models["together"]["meta/llama"]; !ok {
		t.Error("together_ai must map to together")
	}
	if len(tab.Models["openai"]) != 1 || tab.Models["bedrock"] != nil {
		t.Errorf("non-billable or foreign entries kept: %v", tab.Models)
	}
	var back Table
	if err := json.Unmarshal(render(tab), &back); err != nil || back.Models["groq"]["llama-3.3-70b"][1] != 0.79 {
		t.Fatalf("render round-trip: %v %v", err, back)
	}
	if _, err := convert([]byte("nope"), ""); err == nil {
		t.Error("invalid JSON must fail")
	}
}
