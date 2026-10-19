// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// PII kinds.
const (
	kindEmail = "email"
	kindPhone = "phone"
	kindIBAN  = "iban"
	kindCard  = "credit_card"
	kindSSN   = "ssn"
	kindIP    = "ip_address"
)

var piiKinds = []string{kindEmail, kindPhone, kindIBAN, kindCard, kindSSN, kindIP}

// pii finds personal data: e-mail addresses, phone numbers, IBANs,
// credit card numbers, US social security numbers and IP addresses,
// plus custom patterns. The built-in kinds are hand-written scanners,
// not regular expressions: one pass over the text finds every
// candidate, and checksums (Luhn, IBAN mod-97) weed out look-alikes.
type pii struct {
	Kinds    []string    `yaml:"kinds"`    // only these kinds; default all
	Validate *bool       `yaml:"validate"` // check checksums and ranges; default true
	Allow    []string    `yaml:"allow"`    // values never reported; "@domain" allows a domain
	Custom   []customPII `yaml:"custom"`

	on       kindSet
	validate bool
	allow    map[string]bool
	custom   []piiPattern
}

// kindSet holds the enabled built-in kinds as fields: the scanners
// consult it per candidate, where a map lookup would dominate.
type kindSet struct{ email, phone, iban, card, ssn, ip bool }

func (k *kindSet) set(kind string) {
	switch kind {
	case kindEmail:
		k.email = true
	case kindPhone:
		k.phone = true
	case kindIBAN:
		k.iban = true
	case kindCard:
		k.card = true
	case kindSSN:
		k.ssn = true
	case kindIP:
		k.ip = true
	}
}

func (k kindSet) numbers() bool { return k.phone || k.iban || k.card || k.ssn || k.ip }

type customPII struct {
	Kind    string `yaml:"kind"`
	Pattern string `yaml:"pattern"`
}

type piiPattern struct {
	kind string
	re   *regexp.Regexp
}

func newPII(settings map[string]any) (any, error) {
	p := &pii{}
	if err := guard.Decode(settings, p); err != nil {
		return nil, err
	}
	p.validate = p.Validate == nil || *p.Validate
	kinds := p.Kinds
	if kinds == nil {
		kinds = piiKinds
	}
	for _, k := range kinds {
		if !slices.Contains(piiKinds, k) {
			return nil, fmt.Errorf("unknown pii kind %q (available: %s)", k, strings.Join(piiKinds, ", "))
		}
		p.on.set(k)
	}
	for i, c := range p.Custom {
		if c.Kind == "" || c.Pattern == "" {
			return nil, fmt.Errorf("custom[%d]: kind and pattern are required", i)
		}
		if slices.Contains(piiKinds, c.Kind) {
			return nil, fmt.Errorf("custom[%d]: kind %q is built in", i, c.Kind)
		}
		re, err := compilePattern(c.Pattern)
		if err != nil {
			return nil, fmt.Errorf("custom[%d]: %w", i, err)
		}
		p.custom = append(p.custom, piiPattern{c.Kind, re})
	}
	if p.on == (kindSet{}) && len(p.custom) == 0 {
		return nil, errors.New("no pii kinds left to detect")
	}
	if len(p.Allow) > 0 {
		p.allow = map[string]bool{}
		for _, a := range p.Allow {
			p.allow[strings.ToLower(a)] = true
		}
	}
	return p, nil
}

func (p *pii) Detect(text string, emit func(guard.Match)) {
	var found []guard.Match
	add := func(kind string, start, end int) {
		if !p.allowed(kind, text[start:end]) && !overlaps(found, start, end) {
			found = append(found, guard.Match{Kind: kind, Start: start, End: end})
		}
	}
	if p.on.email {
		p.emails(text, add)
	}
	if p.on.ip {
		ipv6s(text, add)
	}
	if p.on.numbers() {
		p.tokens(text, add)
	}
	for _, c := range p.custom {
		for _, loc := range c.re.FindAllStringIndex(text, -1) {
			if loc[1] > loc[0] {
				add(c.kind, loc[0], loc[1])
			}
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Start < found[j].Start })
	for _, m := range found {
		emit(m)
	}
}

// allowed reports values listed in allow; for e-mail addresses an
// entry "@example.com" covers the whole domain.
func (p *pii) allowed(kind, value string) bool {
	if p.allow == nil {
		return false
	}
	v := strings.ToLower(value)
	if p.allow[v] {
		return true
	}
	if kind == kindEmail {
		if at := strings.LastIndexByte(v, '@'); at >= 0 {
			return p.allow[v[at:]]
		}
	}
	return false
}

// tokens tries the number and IBAN scanners where a token starts.
// Every candidate has a digit within its first four bytes, so the loop
// jumps from digit run to digit run and looks back from there: for a
// '+' or '(' before the digit, or the two letters of an IBAN.
func (p *pii) tokens(text string, add func(string, int, int)) {
	for i := 0; i < len(text); {
		j := i
		for j < len(text) && !isDigit(text[j]) {
			j++
		}
		if j == len(text) {
			return
		}
		end := -1
		switch s := j; {
		case p.on.iban && j >= 2 && isLetter(text[j-1]) && isLetter(text[j-2]) && (j == 2 || boundaryBefore(text[j-3])):
			end = p.iban(text, j-2, add)
		case s > 0 && (text[s-1] == '+' || text[s-1] == '(') && (s == 1 || boundaryBefore(text[s-2])):
			end = p.number(text, s-1, add)
		case s == 0 || boundaryBefore(text[s-1]):
			end = p.number(text, s, add)
		}
		if end > j {
			i = end
			continue
		}
		for j < len(text) && isDigit(text[j]) {
			j++
		}
		i = j
	}
}

// boundaryBefore reports bytes a token may follow. Non-ASCII bytes
// count as boundaries ("€4111…", "Tel.:+49…", "//10.0.0.1"); '.',
// '-' and digits don't, so "3.14159…" or "v1-2" never start one
// mid-way.
func boundaryBefore(c byte) bool {
	return !isWordByte(c) && c != '.' && c != '-' && c != '+' && c != '@'
}

func isDigit(c byte) bool  { return '0' <= c && c <= '9' }
func isLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func isUpper(c byte) bool  { return 'A' <= c && c <= 'Z' }
