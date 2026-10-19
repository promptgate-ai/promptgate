// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// secrets finds API keys, tokens, private keys and passwords in
// connection strings: PromptGate's curated rules plus the gitleaks set
// (over 200 formats). A rule's regular expression runs only when one
// of its keywords occurs in the text, found for all rules in one pass.
type secrets struct {
	Kinds    []string       `yaml:"kinds"`    // only these kinds
	Exclude  *[]string      `yaml:"exclude"`  // skip these; default generic_api_key
	Gitleaks *bool          `yaml:"gitleaks"` // use the gitleaks set; default true
	Custom   []customSecret `yaml:"custom"`

	rules   []secretRule // in priority order: curated, custom, gitleaks
	index   *guard.MultiIndex
	byWord  [][]int // keyword id → rules
	wordLen []int
	global  secretAllow
	bufs    sync.Pool
}

type customSecret struct {
	Kind     string   `yaml:"kind"`
	Pattern  string   `yaml:"pattern"`
	Keywords []string `yaml:"keywords"`
}

// defaultExclude are rules too noisy for prompts: generic assignment
// patterns that fire on every `api_key = "…"` or `password = "…"` in
// sample code, and cost the most to run.
var defaultExclude = []string{"generic_api_key", "hashicorp_tf_password", "kubernetes_secret_yaml"}

var builtinRules = sync.OnceValues(func() ([]secretRule, struct {
	gitleaks []secretRule
	global   secretAllow
}) {
	c, g, global := loadRules()
	return c, struct {
		gitleaks []secretRule
		global   secretAllow
	}{g, global}
})

func newSecrets(settings map[string]any) (any, error) {
	s := &secrets{bufs: sync.Pool{New: func() any { return &scratch{} }}}
	if err := guard.Decode(settings, s); err != nil {
		return nil, err
	}
	cur, gl := builtinRules()
	all := slices.Clone(cur)
	for i, c := range s.Custom {
		r, err := c.compile()
		if err != nil {
			return nil, fmt.Errorf("custom[%d]: %w", i, err)
		}
		all = append(all, r)
	}
	if s.Gitleaks == nil || *s.Gitleaks {
		all = append(all, gl.gitleaks...)
		s.global = gl.global
	}
	known := map[string]bool{}
	for _, r := range all {
		known[r.kind] = true
	}
	exclude := defaultExclude
	if s.Exclude != nil {
		exclude = *s.Exclude
	}
	for _, k := range append(slices.Clone(s.Kinds), exclude...) {
		if !known[k] && !(s.Exclude == nil && slices.Contains(defaultExclude, k)) {
			return nil, fmt.Errorf("unknown secret kind %q", k)
		}
	}
	for _, r := range all {
		if (len(s.Kinds) == 0 || slices.Contains(s.Kinds, r.kind)) && !slices.Contains(exclude, r.kind) {
			s.rules = append(s.rules, r)
		}
	}
	if len(s.rules) == 0 {
		return nil, errors.New("no secret kinds left to detect")
	}
	s.buildIndex()
	return s, nil
}

func (s *secrets) buildIndex() {
	ids := map[string]int{}
	var words []string
	for ri, r := range s.rules {
		for _, k := range r.keywords {
			id, ok := ids[k]
			if !ok {
				id = len(words)
				ids[k] = id
				words = append(words, k)
				s.byWord = append(s.byWord, nil)
				s.wordLen = append(s.wordLen, len(k))
			}
			s.byWord[id] = append(s.byWord[id], ri)
		}
	}
	s.index = guard.NewMultiIndex(words)
}

func (c customSecret) compile() (secretRule, error) {
	if c.Kind == "" || c.Pattern == "" {
		return secretRule{}, errors.New("kind and pattern are required")
	}
	re, err := compilePattern(c.Pattern)
	if err != nil {
		return secretRule{}, err
	}
	kw := make([]string, len(c.Keywords))
	for i, k := range c.Keywords {
		kw[i] = strings.ToLower(k)
	}
	return secretRule{kind: c.Kind, re: re, keywords: kw}, nil
}

// compilePattern accepts RE2 syntax, or /pattern/flags as PromptGate v1
// did.
func compilePattern(expr string) (*regexp.Regexp, error) {
	if strings.HasPrefix(expr, "/") {
		if i := strings.LastIndex(expr, "/"); i > 0 {
			flags := strings.Map(func(r rune) rune {
				if strings.ContainsRune("ims", r) {
					return r
				}
				return -1
			}, expr[i+1:])
			expr = expr[1:i]
			if flags != "" {
				expr = "(?" + flags + ")" + expr
			}
		}
	}
	return regexp.Compile(expr)
}

func (r secretRule) allowed(secret, match, line string) bool {
	for _, a := range r.allow {
		if a.allows(secret, match, line) {
			return true
		}
	}
	return false
}

// secretSpan picks the secret within a match: the rule's group, else
// the first non-empty group, else the whole match (as gitleaks does).
func secretSpan(loc []int, group int) (int, int) {
	if group > 0 && 2*group+1 < len(loc) && loc[2*group] >= 0 {
		return loc[2*group], loc[2*group+1]
	}
	for g := 1; 2*g+1 < len(loc); g++ {
		if loc[2*g] >= 0 && loc[2*g+1] > loc[2*g] {
			return loc[2*g], loc[2*g+1]
		}
	}
	return loc[0], loc[1]
}

func overlaps(found []guard.Match, start, end int) bool {
	for _, m := range found {
		if start < m.End && m.Start < end {
			return true
		}
	}
	return false
}

func lineOf(text string, start, end int) string {
	if i := strings.LastIndexByte(text[:start], '\n'); i >= 0 {
		start = i + 1
	} else {
		start = 0
	}
	if i := strings.IndexByte(text[end:], '\n'); i >= 0 {
		end += i
	} else {
		end = len(text)
	}
	return text[start:end]
}
