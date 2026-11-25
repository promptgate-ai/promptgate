// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command genpricing turns LiteLLM's public price list into the compact
// table embedded in internal/pricing:
//
//	go run ./tools/genpricing -in litellm.json -out internal/pricing/prices.json
//
// Source: https://github.com/BerriAI/litellm (model_prices_and_context_window.json).
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"
)

// providers maps LiteLLM provider ids to PromptGate preset names.
var providers = map[string]string{
	"openai": "openai", "anthropic": "anthropic", "gemini": "gemini", "groq": "groq",
	"mistral": "mistral", "together_ai": "together", "deepseek": "deepseek",
	"openrouter": "openrouter", "xai": "xai", "cohere": "cohere", "cohere_chat": "cohere",
	"moonshot": "kimi",
}

var billableModes = map[string]bool{"chat": true, "responses": true, "completion": true, "embedding": true}

type entry struct {
	Provider   string  `json:"litellm_provider"`
	Mode       string  `json:"mode"`
	Input      float64 `json:"input_cost_per_token"`
	Output     float64 `json:"output_cost_per_token"`
	CacheRead  float64 `json:"cache_read_input_token_cost"`
	CacheWrite float64 `json:"cache_creation_input_token_cost"`
}

// Table is the embedded format: USD per million tokens as
// [input, output, cache_read, cache_write] per provider and model.
type Table struct {
	Generated string                           `json:"generated"`
	Source    string                           `json:"source"`
	Models    map[string]map[string][4]float64 `json:"models"`
}

func convert(raw []byte, generated string) (Table, error) {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return Table{}, err
	}
	t := Table{Generated: generated, Source: "LiteLLM model_prices_and_context_window.json", Models: map[string]map[string][4]float64{}}
	for name, msg := range all {
		var e entry
		if json.Unmarshal(msg, &e) != nil || !billableModes[e.Mode] {
			continue
		}
		preset, ok := providers[e.Provider]
		if !ok || (e.Input == 0 && e.Output == 0) {
			continue
		}
		model := strings.TrimPrefix(name, e.Provider+"/")
		if t.Models[preset] == nil {
			t.Models[preset] = map[string][4]float64{}
		}
		t.Models[preset][model] = [4]float64{perM(e.Input), perM(e.Output), perM(e.CacheRead), perM(e.CacheWrite)}
	}
	return t, nil
}

// perM converts USD per token to USD per million tokens, rounded to
// remove float noise (1.5e-07 → 0.15).
func perM(perToken float64) float64 {
	return math.Round(perToken*1e6*1e6) / 1e6
}

// render writes one model per line so updates diff cleanly.
func render(t Table) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "{\n  \"generated\": %q,\n  \"source\": %q,\n  \"models\": {\n", t.Generated, t.Source)
	provs := keys(t.Models)
	for pi, p := range provs {
		fmt.Fprintf(&b, "    %q: {\n", p)
		models := keys(t.Models[p])
		for mi, m := range models {
			v := t.Models[p][m]
			sep := ","
			if mi == len(models)-1 {
				sep = ""
			}
			fmt.Fprintf(&b, "      %q: [%g, %g, %g, %g]%s\n", m, v[0], v[1], v[2], v[3], sep)
		}
		sep := ","
		if pi == len(provs)-1 {
			sep = ""
		}
		fmt.Fprintf(&b, "    }%s\n", sep)
	}
	b.WriteString("  }\n}\n")
	return []byte(b.String())
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func main() {
	in := flag.String("in", "", "LiteLLM JSON file")
	out := flag.String("out", "internal/pricing/prices.json", "output file")
	flag.Parse()
	raw, err := os.ReadFile(*in)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	t, err := convert(raw, time.Now().UTC().Format("2006-01-02"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, render(t), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
