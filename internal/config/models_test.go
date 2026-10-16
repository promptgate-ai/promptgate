// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import "testing"

func TestModels(t *testing.T) {
	path := write(t, `models:
  fast:
    provider: groq
    model: llama-3.3-70b-versatile
    system: Be brief.
    params: {temperature: 0.2, max_tokens: 500}
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Models["fast"]
	if m.Provider != "groq" || m.System != "Be brief." || m.Params["temperature"] != 0.2 || m.Params["max_tokens"] != 500 {
		t.Errorf("model = %+v", m)
	}
	bad := map[string]string{
		"bad name":     "models:\n  'bad name': {provider: openai, model: x}\n",
		"no model":     "models:\n  a: {provider: openai}\n",
		"reserved key": "models:\n  a: {provider: openai, model: x, params: {stream: true}}\n",
		"leading dot":  "models:\n  .a: {provider: openai, model: x}\n",
	}
	for name, body := range bad {
		if _, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}
