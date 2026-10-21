// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package pricing turns token usage into USD. Prices live in memory: an
// embedded table generated from LiteLLM's public price list
// (tools/genpricing), overridden per model from promptgate.yaml.
package pricing

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

//go:embed prices.json
var builtinJSON []byte

// Price is USD per million tokens.
type Price struct {
	Input, Output, CacheRead, CacheWrite float64
}

// Cost returns the USD cost of u. Cache reads without a dedicated price
// are billed as input; cache writes likewise.
func (p Price) Cost(u usage.Usage) float64 {
	cacheRead, cacheWrite := p.CacheRead, p.CacheWrite
	if cacheRead == 0 {
		cacheRead = p.Input
	}
	if cacheWrite == 0 {
		cacheWrite = p.Input
	}
	return (float64(u.Input)*p.Input + float64(u.Output)*p.Output +
		float64(u.CacheRead)*cacheRead + float64(u.CacheWrite)*cacheWrite) / 1e6
}

type provider struct {
	exact    map[string]Price
	prefixes []string // model names, longest first, for prefix matching
}

// Table is an immutable price index.
type Table struct {
	Generated string
	providers map[string]*provider
}

type fileFormat struct {
	Generated string                           `json:"generated"`
	Models    map[string]map[string][4]float64 `json:"models"`
}

// New builds a table from the embedded prices plus config overrides.
func New(overrides map[string]config.Price) (*Table, error) {
	var f fileFormat
	if err := json.Unmarshal(builtinJSON, &f); err != nil {
		return nil, fmt.Errorf("pricing: embedded table: %w", err)
	}
	t := &Table{Generated: f.Generated, providers: map[string]*provider{}}
	for prov, models := range f.Models {
		for model, v := range models {
			t.set(prov, model, Price{Input: v[0], Output: v[1], CacheRead: v[2], CacheWrite: v[3]})
		}
	}
	for key, p := range overrides {
		prov, model, ok := strings.Cut(key, "/")
		if !ok {
			return nil, fmt.Errorf("pricing: key %q must be provider/model", key)
		}
		t.set(prov, model, Price{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheWrite: p.CacheWrite})
	}
	for _, p := range t.providers {
		p.prefixes = make([]string, 0, len(p.exact))
		for m := range p.exact {
			p.prefixes = append(p.prefixes, m)
		}
		sort.Slice(p.prefixes, func(i, j int) bool { return len(p.prefixes[i]) > len(p.prefixes[j]) })
	}
	return t, nil
}

func (t *Table) set(prov, model string, p Price) {
	if t.providers[prov] == nil {
		t.providers[prov] = &provider{exact: map[string]Price{}}
	}
	t.providers[prov].exact[model] = p
}

// Lookup finds the price of a model: exact match first, then the longest
// known model name the given one starts with — so a dated snapshot such
// as "gpt-4o-mini-2024-07-18" falls back to "gpt-4o-mini".
func (t *Table) Lookup(provider, model string) (Price, bool) {
	p := t.providers[provider]
	if p == nil || model == "" {
		return Price{}, false
	}
	if price, ok := p.exact[model]; ok {
		return price, true
	}
	for _, name := range p.prefixes {
		if strings.HasPrefix(model, name) {
			return p.exact[name], true
		}
	}
	return Price{}, false
}

// Len returns the number of priced models.
func (t *Table) Len() int {
	n := 0
	for _, p := range t.providers {
		n += len(p.exact)
	}
	return n
}

// Each calls fn for every priced model, sorted by provider and model.
func (t *Table) Each(fn func(provider, model string, p Price)) {
	provs := make([]string, 0, len(t.providers))
	for name := range t.providers {
		provs = append(provs, name)
	}
	sort.Strings(provs)
	for _, prov := range provs {
		models := make([]string, 0, len(t.providers[prov].exact))
		for m := range t.providers[prov].exact {
			models = append(models, m)
		}
		sort.Strings(models)
		for _, m := range models {
			fn(prov, m, t.providers[prov].exact[m])
		}
	}
}
