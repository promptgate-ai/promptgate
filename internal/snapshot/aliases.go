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
		out[name] = a
	}
	return out, nil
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
