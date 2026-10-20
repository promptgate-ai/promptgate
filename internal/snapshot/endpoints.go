// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"fmt"
	"sort"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
)

// buildEndpoints compiles the endpoints and checks that an explicit
// alias reference ("promptgate:fast") names a configured alias.
func buildEndpoints(cfg *config.Config, aliases map[string]*Alias) (*endpoint.Set, error) {
	slugs := make([]string, 0, len(cfg.Endpoints))
	for slug := range cfg.Endpoints {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	for _, slug := range slugs {
		model := cfg.Endpoints[slug].Model
		if name, ok := strings.CutPrefix(model, AliasPrefix); ok && aliases[name] == nil {
			return nil, fmt.Errorf("endpoints.%s: model: unknown alias %q", slug, name)
		}
	}
	loc, _ := cfg.Budgets.Location() // validated on load
	return endpoint.CompileAll(cfg.Endpoints, loc)
}
