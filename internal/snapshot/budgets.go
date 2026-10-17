// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// Budgets are the resolved spend limits of a snapshot.
type Budgets struct {
	Total           config.Budget
	Keys, Providers Scoped[config.Budget]
	Empty           bool // nothing configured: skip the stage
}

func buildBudgets(cfg *config.Config, providers *catalog.Set) (Budgets, error) {
	b := cfg.Budgets
	out := Budgets{Total: b.Total, Empty: b.IsZero()}
	same := func(v config.Budget) config.Budget { return v }
	var err error
	if out.Keys, err = scoped("budgets.keys", b.Keys, anyName, same); err != nil {
		return out, err
	}
	out.Providers, err = scoped("budgets.providers", b.Providers, hasProvider(providers), same)
	return out, err
}
