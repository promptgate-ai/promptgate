// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command gensecrets turns the gitleaks rule set into the table the
// secrets guardrail embeds:
//
//	go run ./tools/gensecrets -in gitleaks.toml -out internal/guard/builtin/secrets.json
//
// Source: https://github.com/gitleaks/gitleaks (config/gitleaks.toml),
// MIT License, Copyright (c) 2019 Zachary Rice. Path-only rules and
// path/commit allowlists apply to repositories, not requests, and are
// left out. Every regex is compiled before it is written.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

type gitleaks struct {
	Allowlist allowlist
	Rules     []struct {
		ID          string
		Regex       string
		Keywords    []string
		Entropy     float64
		SecretGroup int
		Allowlists  []allowlist
	}
}

type allowlist struct {
	Condition   string
	RegexTarget string
	Regexes     []string
	Stopwords   []string
}

// Table is the generated file.
type Table struct {
	Source    string `json:"source"`
	Generated string `json:"generated"`
	Global    Allow  `json:"global"`
	Rules     []Rule `json:"rules"`
}

// Rule is one secret format.
type Rule struct {
	Kind     string   `json:"kind"`
	Regex    string   `json:"regex"`
	Keywords []string `json:"keywords"`
	Entropy  float64  `json:"entropy,omitempty"`
	Group    int      `json:"group,omitempty"`
	// Anchored: the keyword is a literal inside every match, so the
	// regexp only needs to run around its occurrences.
	Anchored bool `json:"anchored,omitempty"`
	// Reach is the longest possible match in bytes; windows around a
	// keyword need no more. 0 when unbounded.
	Reach int     `json:"reach,omitempty"`
	Allow []Allow `json:"allow,omitempty"`
}

// Allow skips findings: a regex matching the target (secret, match or
// line), or a stopword inside the secret. All requires both to hold.
type Allow struct {
	All       bool     `json:"all,omitempty"`
	Target    string   `json:"target,omitempty"`
	Regexes   []string `json:"regexes,omitempty"`
	Stopwords []string `json:"stopwords,omitempty"`
}

func convert(raw []byte, date string) (*Table, error) {
	var g gitleaks
	if _, err := toml.NewDecoder(bytes.NewReader(raw)).Decode(&g); err != nil {
		return nil, err
	}
	t := &Table{Source: "gitleaks config/gitleaks.toml (MIT, Copyright (c) 2019 Zachary Rice)", Generated: date}
	var err error
	if t.Global, err = allow(g.Allowlist); err != nil {
		return nil, fmt.Errorf("global allowlist: %w", err)
	}
	for _, r := range g.Rules {
		if r.Regex == "" {
			continue // path-only rule
		}
		if _, err := regexp.Compile(r.Regex); err != nil {
			return nil, fmt.Errorf("%s: %w", r.ID, err)
		}
		out := Rule{Kind: strings.ReplaceAll(r.ID, "-", "_"), Regex: r.Regex, Entropy: r.Entropy, Group: r.SecretGroup}
		for _, k := range r.Keywords {
			out.Keywords = append(out.Keywords, strings.ToLower(k))
		}
		// A literal every match contains is a sharper keyword than
		// gitleaks' (often common words such as "password" or "secret")
		// and lets the guard search only around it.
		if kw, ok := keywordOverride[out.Kind]; ok {
			out.Keywords, out.Anchored = kw, true
		} else if lit := requiredLiteral(r.Regex); len(lit) >= 3 && len(lit) >= shortestKeyword(out.Keywords) {
			out.Keywords, out.Anchored = []string{lit}, true
		}
		if n := maxLen(r.Regex); n > 0 {
			out.Reach = n
		}
		for _, a := range r.Allowlists {
			conv, err := allow(a)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.ID, err)
			}
			if len(conv.Regexes)+len(conv.Stopwords) > 0 {
				out.Allow = append(out.Allow, conv)
			}
		}
		t.Rules = append(t.Rules, out)
	}
	sort.Slice(t.Rules, func(i, j int) bool { return t.Rules[i].Kind < t.Rules[j].Kind })
	return t, nil
}

// keywordOverride sharpens rules whose only literal is too common to
// prefilter on. vault_service_token's legacy "s." tokens (before Vault
// 1.10) would wake on almost every line of code; current hvs. tokens
// are still found.
var keywordOverride = map[string][]string{
	"vault_service_token": {"hvs."},
}

// shortestKeyword bounds how selective a rule's keywords are: any one
// of them wakes the rule.
func shortestKeyword(ks []string) int {
	n := 1 << 30
	for _, k := range ks {
		n = min(n, len(k))
	}
	return n
}

func allow(a allowlist) (Allow, error) {
	for _, re := range a.Regexes {
		if _, err := regexp.Compile(re); err != nil {
			return Allow{}, err
		}
	}
	target := a.RegexTarget
	if target == "secret" {
		target = ""
	}
	stop := make([]string, len(a.Stopwords))
	for i, s := range a.Stopwords {
		stop[i] = strings.ToLower(s)
	}
	return Allow{All: strings.EqualFold(a.Condition, "AND"), Target: target, Regexes: a.Regexes, Stopwords: stop}, nil
}

func main() {
	in := flag.String("in", "", "gitleaks.toml")
	out := flag.String("out", "internal/guard/builtin/secrets.json", "output file")
	flag.Parse()
	raw, err := os.ReadFile(*in)
	if err == nil {
		var t *Table
		if t, err = convert(raw, time.Now().UTC().Format("2006-01-02")); err == nil {
			b, _ := json.MarshalIndent(t, "", " ")
			err = os.WriteFile(*out, append(b, '\n'), 0o644)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
