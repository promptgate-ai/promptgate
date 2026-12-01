// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"slices"
	"strings"
)

// Protection is a ready-made set of guardrails that setup writes.
type Protection string

// The protection levels, recommended first.
const (
	ProtectRecommended Protection = "recommended"
	ProtectStrict      Protection = "strict"
	ProtectLog         Protection = "log"
	ProtectOff         Protection = "off"
)

// Protections lists the levels in the order setup offers them.
var Protections = []Protection{ProtectRecommended, ProtectStrict, ProtectLog, ProtectOff}

// Describe says in a line what a level does.
func (p Protection) Describe() string {
	switch p {
	case ProtectRecommended:
		return "mask secrets, redact personal data (restored in answers), block prompt injection (masked in tool results), trim tool output"
	case ProtectStrict:
		return "block secrets, mask personal data, block injection in tool results too, refuse unreadable files"
	case ProtectLog:
		return "only record what the guardrails would do — a dry run"
	}
	return "no guardrails"
}

// ParseProtection reads a level name.
func ParseProtection(s string) (Protection, error) {
	p := Protection(strings.ToLower(strings.TrimSpace(s)))
	if !slices.Contains(Protections, p) {
		return "", fmt.Errorf("unknown protection %q (use recommended, strict, log or off)", s)
	}
	return p, nil
}

// Secrets are masked, not blocked, in the recommended level: a coding
// agent that read a .env file keeps the tool result in its history, so
// a block would refuse every later request of the session. Injection in
// tool results is masked for the same reason.
var protectionGuards = map[Protection]string{
	ProtectRecommended: `  secrets: { action: mask }              # API keys, tokens, private keys → [AWS_ACCESS_KEY] …
  pii: { action: redact }                # e-mail, phone, IBAN, card, SSN, IP → [[EMAIL_001]], restored in answers
  prompt_injection: { roles: { user: block, tool: mask } }   # in your prompts: 422; in pages and files the agent reads: masked
  token_saver: {}                        # trim tool output: escape codes, repeats, huge logs
  commands: {}                           # model answers with download-and-run commands: 422
`,
	ProtectStrict: `  secrets: {}                            # API keys, tokens, private keys: 422
  pii: { action: mask }                  # e-mail, phone, IBAN, card, SSN, IP → [EMAIL] …
  prompt_injection: { roles: [user, tool] }   # also in web pages and files the agent reads: 422
  attachments: { unreadable: block }     # files the guardrails can't read
  token_saver: {}                        # trim tool output: escape codes, repeats, huge logs
  commands: {}                           # model answers with download-and-run commands: 422
`,
	ProtectLog: `  secrets: { action: log }               # record findings, change nothing
  pii: { action: log }
  prompt_injection: { action: log }
  token_saver: { action: log }           # report what trimming would save
  commands: { action: log }
`,
}

// PickGuard is a guard setup offers on its own, with the line it writes.
type PickGuard struct {
	Name, About, Line string
	Recommended       bool // on in the recommended level
}

// PickGuards are the guards setup lets people pick one by one.
var PickGuards = []PickGuard{
	{"secrets", "API keys, tokens, private keys — masked", "  secrets: { action: mask }              # API keys, tokens, private keys → [AWS_ACCESS_KEY] …\n", true},
	{"pii", "e-mail, phone, IBAN, cards — restored in answers", "  pii: { action: redact }                # e-mail, phone, IBAN, card, SSN, IP → [[EMAIL_001]], restored in answers\n", true},
	{"prompt_injection", "takeover attempts — 422 in your prompts, masked in what the agent reads", "  prompt_injection: { roles: { user: block, tool: mask } }   # in your prompts: 422; in pages and files the agent reads: masked\n", true},
	{"token_saver", "trims tool output: escape codes, repeats, huge logs", "  token_saver: {}                        # trim tool output: escape codes, repeats, huge logs\n", true},
	{"attachments", "refuse files the guardrails can't read", "  attachments: { unreadable: block }     # files the guardrails can't read\n", false},
	{"commands", "refuse model answers that download and run code — 422", "  commands: {}                           # model answers with download-and-run commands: 422\n", true},
}

// GuardrailsYAMLFor renders the guardrails: block for guards picked one
// by one (names from PickGuards), with the rest as comments.
func GuardrailsYAMLFor(names []string) string {
	var on strings.Builder
	for _, g := range PickGuards {
		if slices.Contains(names, g.Name) {
			on.WriteString(g.Line)
		}
	}
	if on.Len() == 0 {
		return GuardrailsYAML(ProtectOff)
	}
	return strings.Replace(GuardrailsYAML(ProtectOff), "(protection: off).\n# guardrails:\n#   secrets: { action: mask }\n#   pii: { action: redact }\n#   prompt_injection: {}\n",
		"(picked one by one).\nguardrails:\n"+on.String(), 1)
}

// GuardrailsYAML renders the guardrails: block for a level, with the
// other guards as comments; off renders only the comments.
func GuardrailsYAML(p Protection) string {
	var b strings.Builder
	b.WriteString("# Guardrails inspect requests before any provider sees them (protection: " + string(p) + ").\n")
	if g := protectionGuards[p]; g != "" {
		b.WriteString("guardrails:\n" + g)
	} else {
		b.WriteString("# guardrails:\n#   secrets: { action: mask }\n#   pii: { action: redact }\n#   prompt_injection: {}\n")
	}
	b.WriteString(`#   pii_contextual: { provider: openai, model: gpt-4o-mini }   # names, addresses — asks a model
#   prompt_injection_contextual: { provider: openai, model: gpt-4o-mini }   # injections in tool results, any wording — asks a model
#   keywords: { words: ["Project Falcon"] }      # 422 when found
#   length: { max_chars: 400000 }
#   keys:
#     ci: { keywords: { action: log }, ip_allowlist: { allow: [10.20.0.0/16] } }
`)
	return b.String()
}

// defaultGuardrails apply when there is no config file at all (a
// container started without one): the recommended level.
func defaultGuardrails(getenv func(string) string, cfg *Config) error {
	return decode([]byte("guardrails:\n"+protectionGuards[ProtectRecommended]), getenv, cfg)
}
