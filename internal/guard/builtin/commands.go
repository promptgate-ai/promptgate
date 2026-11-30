// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"fmt"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/cmdscan"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

// commands reads model answers for commands that download and run code,
// hide it or make it start on its own — what a poisoned model slips in
// for a coding agent to execute (internal/cmdscan has the patterns).
type commands struct {
	// Kinds limits the check to these kinds; empty: all.
	Kinds []string `yaml:"kinds"`
	// Allow skips a finding whose command contains one of these, e.g.
	// your own install URL: https://install.example.com.
	Allow []string `yaml:"allow"`
	kinds map[string]bool
}

func newCommands(settings map[string]any) (any, error) {
	c := &commands{}
	if err := guard.Decode(settings, c); err != nil {
		return nil, err
	}
	known := make([]string, 0, len(cmdscan.Kinds))
	for k := range cmdscan.Kinds {
		known = append(known, k)
	}
	slices.Sort(known)
	if len(c.Kinds) > 0 {
		c.kinds = map[string]bool{}
		for _, k := range c.Kinds {
			if _, ok := cmdscan.Kinds[k]; !ok {
				return nil, fmt.Errorf("unknown kind %q (known: %s)", k, strings.Join(known, ", "))
			}
			c.kinds[k] = true
		}
	}
	for i, a := range c.Allow {
		if strings.TrimSpace(a) == "" {
			return nil, fmt.Errorf("allow[%d] is empty", i)
		}
	}
	return c, nil
}

func (c *commands) Detect(text string, emit func(guard.Match)) {
	for _, f := range cmdscan.Scan(text) {
		if c.kinds != nil && !c.kinds[f.Kind] || c.allowed(f.Match) {
			continue
		}
		emit(guard.Match{Kind: f.Kind})
	}
}

// Suspect: a word a command starts with.
func (c *commands) Suspect(text string) bool { return cmdscan.Suspicious(text) }

func (c *commands) allowed(match string) bool {
	return slices.ContainsFunc(c.Allow, func(a string) bool { return strings.Contains(match, a) })
}
