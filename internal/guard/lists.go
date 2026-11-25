// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/lists"
)

// ListSpec says which settings of a guard lists may extend.
type ListSpec struct {
	// Into are the settings a list may extend; the first is the default.
	Into []string
	// Item turns one entry into what the setting holds; nil keeps the
	// string. kind is the source's kind setting.
	Item func(into, kind, entry string) any
	// Needed: the guard checks nothing without entries, so a rule whose
	// lists brought none (a URL not fetched yet, an empty file) is off
	// instead of failing the load. Judged after the scopes are merged: a
	// key's own words keep the guard on under an empty global list.
	Needed bool
}

// fromLists marks a rule whose entries came (partly) from lists; build
// removes it.
const fromLists = "\x00from_lists"

// ExpandLists replaces the lists setting of every rule with the entries
// it names, appended to the setting each source extends. rules is not
// changed.
func ExpandLists(rules config.GuardRules, r lists.Resolver) (config.GuardRules, error) {
	var out config.GuardRules
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		rule := rules[name]
		raw, ok := rule["lists"]
		if !ok {
			continue
		}
		if out == nil {
			out = maps.Clone(rules)
		}
		expanded, err := expandRule(name, rule, raw, r)
		if err != nil {
			return nil, fmt.Errorf("%s.lists: %w", name, err)
		}
		out[name] = expanded
	}
	if out == nil {
		return rules, nil
	}
	return out, nil
}

func expandRule(name string, rule config.GuardRule, raw any, r lists.Resolver) (config.GuardRule, error) {
	spec, ok := lookup(name)
	if !ok {
		return nil, fmt.Errorf("unknown guardrail (available: %s)", strings.Join(Names(), ", "))
	}
	if spec.Lists == nil {
		return nil, fmt.Errorf("%s takes no lists", name)
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("want a list of {file: …} or {url: …}")
	}
	out := maps.Clone(rule)
	delete(out, "lists")
	for i, item := range items {
		src, err := lists.Decode(item)
		if err != nil {
			return nil, fmt.Errorf("%d: %w", i, err)
		}
		into := src.Into
		if into == "" {
			into = spec.Lists.Into[0]
		} else if !slices.Contains(spec.Lists.Into, into) {
			return nil, fmt.Errorf("%d: into %s: use %s", i, into, strings.Join(spec.Lists.Into, " or "))
		}
		entries, err := r.Entries(src)
		if err != nil {
			return nil, err
		}
		have, _ := out[into].([]any)
		if out[into] != nil && have == nil {
			return nil, fmt.Errorf("%s must be a list to add a list's entries", into)
		}
		have = slices.Clone(have)
		for _, e := range entries {
			if spec.Lists.Item != nil {
				have = append(have, spec.Lists.Item(into, src.Kind, e))
			} else {
				have = append(have, e)
			}
		}
		out[into] = have
	}
	if spec.Lists.Needed {
		out[fromLists] = true
	}
	return out, nil
}

// listsEmpty reports, and removes, the mark of a rule that needs entries
// and whose lists brought none.
func listsEmpty(spec Spec, settings map[string]any) bool {
	if _, ok := settings[fromLists]; !ok {
		return false
	}
	delete(settings, fromLists)
	return !slices.ContainsFunc(spec.Lists.Into, func(f string) bool {
		v, _ := settings[f].([]any)
		return len(v) > 0
	})
}

// ListSources returns every lists entry in rules that decodes, for the
// fetcher and the CLI; broken ones are left to ExpandLists to report.
func ListSources(rules config.GuardRules) []lists.Source {
	var out []lists.Source
	for _, name := range slices.Sorted(maps.Keys(rules)) {
		items, _ := rules[name]["lists"].([]any)
		for _, item := range items {
			if s, err := lists.Decode(item); err == nil {
				out = append(out, s)
			}
		}
	}
	return out
}
