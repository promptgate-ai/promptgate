// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// AliasPrefix marks an explicit alias reference: "promptgate:fast".
const AliasPrefix = "promptgate:"

// Alias is a model alias resolved against the provider table.
type Alias struct {
	Name     string
	Provider *catalog.Provider
	Model    string
	System   string
	// Params are pre-encoded so requests only splice bytes.
	Params []Param
	// Fallbacks are tried in order when Trigger matches the failure.
	Fallbacks []Fallback
	Trigger   config.Trigger
}

// Fallback is one resolved fallbacks entry.
type Fallback struct {
	Provider *catalog.Provider
	Model    string
	// Alias supplies system prompt and params: the named alias, or for a
	// "provider:model" entry the alias that declared it.
	Alias *Alias
}

// Param is one request field an alias sets when the client didn't.
type Param struct {
	Key string
	Raw []byte // JSON value
}

func buildAliases(cfg *config.Config, providers *catalog.Set) (map[string]*Alias, error) {
	out := make(map[string]*Alias, len(cfg.Models))
	for name, m := range cfg.Models {
		p, ok := providers.Get(m.Provider)
		if !ok {
			return nil, fmt.Errorf("models.%s: unknown provider %q", name, m.Provider)
		}
		a := &Alias{Name: name, Provider: p, Model: m.Model, System: m.System}
		keys := make([]string, 0, len(m.Params))
		for k := range m.Params {
			keys = append(keys, k)
		}
		sort.Strings(keys) // deterministic request bodies
		for _, k := range keys {
			raw, err := json.Marshal(m.Params[k])
			if err != nil {
				return nil, fmt.Errorf("models.%s.params.%s: %w", name, k, err)
			}
			a.Params = append(a.Params, Param{Key: k, Raw: raw})
		}
		trigger, err := config.ParseTrigger(m.FallbackOn)
		if err != nil {
			return nil, fmt.Errorf("models.%s.%w", name, err)
		}
		a.Trigger = trigger
		out[name] = a
	}
	// Second pass: fallbacks may name aliases defined anywhere.
	for name, m := range cfg.Models {
		a := out[name]
		for _, ref := range m.Fallbacks {
			fb, err := resolveFallback(ref, a, out, providers)
			if err != nil {
				return nil, fmt.Errorf("models.%s.fallbacks: %w", name, err)
			}
			a.Fallbacks = append(a.Fallbacks, fb)
		}
	}
	return out, nil
}

// resolveFallback reads "alias" or "provider:model". A named alias is used
// with its own primary target only — fallbacks don't chain.
func resolveFallback(ref string, owner *Alias, aliases map[string]*Alias, providers *catalog.Set) (Fallback, error) {
	if target, ok := aliases[strings.TrimPrefix(ref, AliasPrefix)]; ok {
		return Fallback{Provider: target.Provider, Model: target.Model, Alias: target}, nil
	}
	prov, model, ok := strings.Cut(ref, ":")
	if p, known := providers.Get(prov); ok && known && model != "" {
		return Fallback{Provider: p, Model: model, Alias: owner}, nil
	}
	return Fallback{}, fmt.Errorf("%q is neither an alias nor provider:model with a known provider", ref)
}

// Alias resolves a requested model name. "promptgate:<name>" must name an
// alias (explicit is true so callers can reject unknown ones); a bare name
// matches an alias of exactly that name.
func (s *Snapshot) Alias(model string) (a *Alias, explicit bool) {
	if name, ok := strings.CutPrefix(model, AliasPrefix); ok {
		return s.Aliases[name], true
	}
	return s.Aliases[model], false
}
