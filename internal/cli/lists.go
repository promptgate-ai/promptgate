// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"path/filepath"
	"slices"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/lists"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// listStore is where the copies of URL lists live; without a data
// directory URLs have no entries.
func (a *App) listStore() lists.Local {
	dir, err := a.Paths.DataDir()
	if err != nil {
		return lists.Local{}
	}
	return lists.Local{Dir: filepath.Join(dir, "lists")}
}

// buildSnapshot builds what start serves, guardrail lists included.
func (a *App) buildSnapshot(cfg *config.Config) (*snapshot.Snapshot, error) {
	return snapshot.Build(cfg, a.Catalog, a.Getenv, snapshot.WithLists(a.listStore()))
}

// listSources are the lists entries of every scope's rules.
func listSources(cfg *config.Config) []lists.Source {
	var out []lists.Source
	cfg.Guardrails.EachRules(func(_ string, rules config.GuardRules) {
		out = append(out, guard.ListSources(rules)...)
	})
	return out
}

// listFiles are the files lists read, which start watches.
func listFiles(cfg *config.Config) []string {
	var out []string
	for _, s := range listSources(cfg) {
		if s.File != "" && !slices.Contains(out, s.File) {
			out = append(out, s.File)
		}
	}
	slices.Sort(out)
	return out
}

// watchSet is the files start watches: the config, keys file and
// endpoints directory, then the list files of the running config.
type watchSet struct {
	mu    sync.Mutex
	base  []string
	extra []string
}

func (w *watchSet) paths() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append(slices.Clone(w.base), w.extra...)
}

func (w *watchSet) setExtra(files []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.extra = files
}
