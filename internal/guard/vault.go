// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"fmt"
	"strings"
)

// Vault maps redaction tokens to the values they replace, for one
// request. The same value gets the same token, so a model that sees an
// address twice knows it is one address. Tokens are numbered per kind
// and never shared between requests: correlatable tokens would leak
// data themselves.
type Vault struct {
	byValue map[string]string
	pairs   []Pair
	counts  map[string]int
}

// Pair is one token and the value it stands for.
type Pair struct{ Token, Value string }

// Token returns the token for value, creating it on first use:
// "[[EMAIL_001]]". Token text is limited to A–Z, 0–9 and '_', which
// survive JSON and model output unchanged.
func (v *Vault) Token(kind, value string) string {
	if t, ok := v.byValue[value]; ok {
		return t
	}
	if v.byValue == nil {
		v.byValue, v.counts = map[string]string{}, map[string]int{}
	}
	label := tokenLabel(kind)
	v.counts[label]++
	t := fmt.Sprintf("[[%s_%03d]]", label, v.counts[label])
	v.byValue[value] = t
	v.pairs = append(v.pairs, Pair{t, value})
	return t
}

// Pairs lists the tokens in the order they were created.
func (v *Vault) Pairs() []Pair {
	if v == nil {
		return nil
	}
	return v.pairs
}

func tokenLabel(kind string) string {
	l := strings.Map(func(r rune) rune {
		switch {
		case 'a' <= r && r <= 'z':
			return r - 'a' + 'A'
		case 'A' <= r && r <= 'Z', '0' <= r && r <= '9':
			return r
		}
		return '_'
	}, kind)
	if l == "" {
		return "REDACTED"
	}
	return l
}
