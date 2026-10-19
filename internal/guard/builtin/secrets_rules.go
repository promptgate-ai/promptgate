// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"
)

// secretRule is one secret format, compiled.
type secretRule struct {
	kind     string
	re       *regexp.Regexp
	keywords []string // lowercase; the rule runs only when one occurs
	entropy  float64  // minimum Shannon entropy of the secret
	group    int      // capture group holding the secret; 0: first non-empty group, else the match
	// anchored: every match contains a keyword, so the regexp runs only
	// in windows around keyword occurrences.
	anchored bool
	reach    int // longest match in bytes; 0 when unbounded
	// wordStart: the match must begin at a word boundary. Curated rules
	// check it here instead of with a leading \b, which would keep Go's
	// regexp from skipping ahead to the literal prefix.
	wordStart bool
	allow     []secretAllow
	reject    func(secret string) bool // extra filter for curated rules
}

type secretAllow struct {
	all       bool   // regexes and stopwords must both hold
	target    string // "", "match" or "line"
	regexes   []*regexp.Regexp
	stopwords []string
}

// curated are PromptGate's own rules: the formats v1 knew, with
// today's OpenAI keys, more LLM providers, PromptGate's pg_ keys and
// passwords in connection strings. They take precedence over the
// gitleaks set where both match.
var curated = []struct {
	kind, re string
	keywords []string
	group    int
	reject   func(string) bool
}{
	{"aws_access_key", `\b(?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16}\b`, []string{"akia", "asia", "abia", "acca"}, 0, nil},
	{"gcp_api_key", `\bAIza[0-9A-Za-z_-]{35}`, []string{"aiza"}, 0, nil},
	{"github_pat", `\bghp_[A-Za-z0-9]{36}\b`, []string{"ghp_"}, 0, nil},
	{"github_fine_grained_pat", `\bgithub_pat_[A-Za-z0-9_]{82}\b`, []string{"github_pat_"}, 0, nil},
	{"github_oauth", `\bgho_[A-Za-z0-9]{36}\b`, []string{"gho_"}, 0, nil},
	{"github_app", `\bghs_[A-Za-z0-9]{36}\b`, []string{"ghs_"}, 0, nil},
	{"github_user", `\bghu_[A-Za-z0-9]{36}\b`, []string{"ghu_"}, 0, nil},
	{"github_refresh", `\bghr_[A-Za-z0-9]{36}\b`, []string{"ghr_"}, 0, nil},
	{"gitlab_pat", `\bglpat-[A-Za-z0-9_-]{20,}`, []string{"glpat-"}, 0, nil},
	{"slack_token", `\bxox[baprs]-[A-Za-z0-9-]{10,}`, []string{"xoxb-", "xoxa-", "xoxp-", "xoxr-", "xoxs-"}, 0, nil},
	{"anthropic_key", `\bsk-ant-[A-Za-z0-9_-]{20,}`, []string{"sk-ant-"}, 0, nil},
	{"openrouter_key", `\bsk-or-v1-[a-f0-9]{64}\b`, []string{"sk-or-"}, 0, nil},
	// Classic, project, service-account and admin keys. The class lets
	// "sk-ant-…" and "sk-or-…" through, so those are rejected here and
	// left to their own rules.
	{"openai_key", `\bsk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{20,}`, []string{"sk-"}, 0, func(s string) bool {
		return strings.HasPrefix(s, "sk-ant-") || strings.HasPrefix(s, "sk-or-")
	}},
	{"groq_key", `\bgsk_[A-Za-z0-9]{48,}`, []string{"gsk_"}, 0, nil},
	{"xai_key", `\bxai-[A-Za-z0-9]{40,}`, []string{"xai-"}, 0, nil},
	{"huggingface_token", `\bhf_[A-Za-z0-9]{30,}`, []string{"hf_"}, 0, nil},
	{"promptgate_key", `\b(pg_[A-Za-z0-9_-]{43})(?:[^A-Za-z0-9_-]|$)`, []string{"pg_"}, 1, nil},
	{"stripe_live", `\b(?:sk|rk)_live_[0-9a-zA-Z]{24,}`, []string{"_live_"}, 0, nil},
	{"stripe_test", `\b(?:sk|rk)_test_[0-9a-zA-Z]{24,}`, []string{"_test_"}, 0, nil},
	{"jwt", `\beyJ[A-Za-z0-9_-]{4,}\.eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{8,}`, []string{"eyj"}, 0, nil},
	{"private_key", `-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]+?-----END [A-Z ]*PRIVATE KEY-----`, []string{"private key-----"}, 0, nil},
	{"npm_token", `\bnpm_[A-Za-z0-9]{36}\b`, []string{"npm_"}, 0, nil},
	{"pypi_token", `\bpypi-[A-Za-z0-9_-]{32,}`, []string{"pypi-"}, 0, nil},
	{"twilio_sid", `\bAC[a-f0-9]{32}\b`, []string{"ac"}, 0, nil},
	{"sendgrid_key", `\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`, []string{"sg."}, 0, nil},
	// scheme://user:password@host — only the password is the secret.
	{"url_credentials", `://[^\s:/@"'<>]{1,64}:([^\s@/"'<>]{3,128})@`, []string{"://"}, 1, func(s string) bool {
		return placeholderRe.MatchString(s)
	}},
}

// placeholder reports token-shaped strings in documentation and
// examples: "sk-xxxxxxxxxxxxxxxxxxxx", "ghp_YOUR_TOKEN_HERE…",
// "sk-proj-example-key-1234…". Only strong signals count — six equal
// characters in a row, or a placeholder word of five or more
// characters — so a real random key is taken for one less than once in
// millions; weaker hints (a short word, few distinct characters) would
// let real AWS keys through.
func placeholder(s string) bool {
	low := strings.ToLower(s)
	for _, w := range []string{"your_", "your-", "_here", "-here", "example", "placeholder", "dummy", "redacted"} {
		if strings.Contains(low, w) {
			return true
		}
	}
	run := 1
	for i := 1; i < len(s); i++ {
		if s[i] != s[i-1] {
			run = 1
		} else if run++; run >= 6 {
			return true
		}
	}
	return false
}

// placeholderRe matches passwords that are clearly not secrets.
var placeholderRe = regexp.MustCompile(`(?i)^(?:\*+|x+|\.+|<[^>]*>|\$\{?[A-Za-z_][A-Za-z0-9_]*\}?|password|passwd|pass|secret|changeme|example)$`)

//go:embed secrets.json
var gitleaksJSON []byte

type gitleaksTable struct {
	Global gitleaksAllow `json:"global"`
	Rules  []struct {
		Kind     string          `json:"kind"`
		Regex    string          `json:"regex"`
		Keywords []string        `json:"keywords"`
		Entropy  float64         `json:"entropy"`
		Group    int             `json:"group"`
		Anchored bool            `json:"anchored"`
		Reach    int             `json:"reach"`
		Allow    []gitleaksAllow `json:"allow"`
	} `json:"rules"`
}

type gitleaksAllow struct {
	All       bool     `json:"all"`
	Target    string   `json:"target"`
	Regexes   []string `json:"regexes"`
	Stopwords []string `json:"stopwords"`
}

// loadRules compiles the curated rules and the embedded gitleaks set.
// The generator compiles every regex, so errors here are bugs.
func loadRules() (curatedRules, gitleaksRules []secretRule, global secretAllow) {
	for _, c := range curated {
		expr, wb := strings.CutPrefix(c.re, `\b`)
		reject := c.reject
		if c.kind != "private_key" && c.kind != "url_credentials" {
			own := c.reject
			reject = func(s string) bool { return placeholder(s) || own != nil && own(s) }
		}
		curatedRules = append(curatedRules, secretRule{kind: c.kind, re: regexp.MustCompile(expr),
			keywords: c.keywords, group: c.group, reject: reject, wordStart: wb, anchored: c.kind != "private_key"})
	}
	var t gitleaksTable
	if err := json.Unmarshal(gitleaksJSON, &t); err != nil {
		panic(fmt.Sprintf("secrets.json: %v", err))
	}
	global = compileAllow(t.Global)
	for _, r := range t.Rules {
		rule := secretRule{kind: r.Kind, re: regexp.MustCompile(r.Regex), keywords: r.Keywords, entropy: r.Entropy,
			group: r.Group, anchored: r.Anchored, reach: r.Reach}
		for _, a := range r.Allow {
			rule.allow = append(rule.allow, compileAllow(a))
		}
		gitleaksRules = append(gitleaksRules, rule)
	}
	return curatedRules, gitleaksRules, global
}

func compileAllow(a gitleaksAllow) secretAllow {
	out := secretAllow{all: a.All, target: a.Target, stopwords: a.Stopwords}
	for _, re := range a.Regexes {
		out.regexes = append(out.regexes, regexp.MustCompile(re))
	}
	return out
}

// allows reports whether an allowlist exempts a finding.
func (a secretAllow) allows(secret, match, line string) bool {
	target := secret
	switch a.target {
	case "match":
		target = match
	case "line":
		target = line
	}
	reHit := false
	for _, re := range a.regexes {
		if re.MatchString(target) {
			reHit = true
			break
		}
	}
	stopHit := false
	lower := strings.ToLower(secret)
	for _, w := range a.stopwords {
		if strings.Contains(lower, w) {
			stopHit = true
			break
		}
	}
	if a.all && len(a.regexes) > 0 && len(a.stopwords) > 0 {
		return reHit && stopHit
	}
	return reHit || stopHit
}

// entropy is the Shannon entropy of s in bits per byte.
func entropy(s string) float64 {
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	h, n := 0.0, float64(len(s))
	for _, c := range counts {
		if c > 0 {
			p := float64(c) / n
			h -= p * math.Log2(p)
		}
	}
	return h
}
