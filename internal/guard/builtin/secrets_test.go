// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// rnd is a fixed, random-looking alphabet sample (no runs a stopword
// would match).
const rnd = "q7XvB2mKp9TzL4wRn8YcHs3JdF6gVa1EuN5tQoWbZr0iMkCxPyGh"

func pick(n int) string { return strings.Repeat(rnd, n/len(rnd)+1)[:n] }

func detect(t *testing.T, settings map[string]any, text string) []string {
	t.Helper()
	impl, err := newSecrets(settings)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	impl.(*secrets).Detect(text, func(m guard.Match) { got = append(got, m.Kind+"="+text[m.Start:m.End]) })
	return got
}

func TestSecretsCurated(t *testing.T) {
	hex := strings.Repeat("3f9a0c7e1b", 7)
	for kind, secret := range map[string]string{
		"aws_access_key":          "AKIA" + strings.ToUpper(pick(16)),
		"gcp_api_key":             "AIza" + pick(35),
		"github_pat":              "ghp_" + pick(36),
		"github_fine_grained_pat": "github_pat_" + pick(82),
		"gitlab_pat":              "glpat-" + pick(20),
		"slack_token":             "xoxb-1234567890-" + pick(24),
		"anthropic_key":           "sk-ant-api03-" + pick(40),
		"openrouter_key":          "sk-or-v1-" + hex[:64],
		"openai_key":              "sk-proj-" + pick(48),
		"groq_key":                "gsk_" + pick(52),
		"xai_key":                 "xai-" + pick(80),
		"huggingface_token":       "hf_" + pick(34),
		"promptgate_key":          "pg_" + pick(43),
		"stripe_live":             "sk_live_" + pick(30),
		"stripe_test":             "rk_test_" + pick(30),
		"jwt":                     "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0In0." + pick(30),
		"private_key":             "-----BEGIN RSA PRIVATE KEY-----\nMIIE" + pick(40) + "\n-----END RSA PRIVATE KEY-----",
		"npm_token":               "npm_" + pick(36),
		"pypi_token":              "pypi-" + pick(40),
		"twilio_sid":              "AC" + hex[:32],
		"sendgrid_key":            "SG." + pick(22) + "." + pick(43),
	} {
		got := detect(t, nil, "config: "+secret+" end")
		if len(got) != 1 || got[0] != kind+"="+secret {
			t.Errorf("%s: %v", kind, got)
		}
	}
}

func TestSecretsSpansAndPlaceholders(t *testing.T) {
	if got := detect(t, nil, "postgres://admin:"+pick(12)+"@db:5432/app"); len(got) != 1 || got[0] != "url_credentials="+pick(12) {
		t.Errorf("only the password is the secret: %v", got)
	}
	key := "pg_" + pick(43)
	if got := detect(t, nil, "("+key+")"); len(got) != 1 || got[0] != "promptgate_key="+key {
		t.Errorf("pg_ key span: %v", got)
	}
	for _, text := range []string{
		"postgres://admin:password@db/app", "redis://u:${REDIS_PW}@h", "mysql://u:****@h", // placeholders
		"sk-ant-api03-abcdefghijklmnopqrstuvwxyz0123456789", // gitleaks stopword
		"api_key = \"" + pick(20) + "\"",                    // generic_api_key is off
		"just sk- and AKIA as words, ghp_ too",
	} {
		if got := detect(t, nil, text); len(got) != 0 {
			t.Errorf("%q: %v", text, got)
		}
	}
	// Turned back on, the generic rule finds assignments.
	if got := detect(t, map[string]any{"exclude": []any{}}, `api_key = "`+pick(24)+`"`); len(got) == 0 {
		t.Error("generic_api_key with exclude: [] found nothing")
	}
}

func TestSecretsGitleaksSet(t *testing.T) {
	hex := strings.Repeat("3f9a0c7e1b", 8)
	for _, text := range []string{"dop_v1_" + hex[:64], "shpat_" + hex[:32], "dapi" + hex[:32]} {
		got := detect(t, nil, "token "+text)
		if len(got) != 1 || !strings.HasSuffix(got[0], "="+text) {
			t.Errorf("%s: %v", text, got)
		}
		if got := detect(t, map[string]any{"gitleaks": false}, "token "+text); len(got) != 0 {
			t.Errorf("gitleaks off still found %v", got)
		}
	}
	// Both sets know GitHub tokens; the curated rule reports it, once.
	if got := detect(t, nil, "ghp_"+pick(36)); len(got) != 1 || !strings.HasPrefix(got[0], "github_pat=") {
		t.Errorf("overlap: %v", got)
	}
}

func TestSecretsSettings(t *testing.T) {
	aws := "AKIA" + strings.ToUpper(pick(16))
	if got := detect(t, map[string]any{"kinds": []any{"github_pat"}}, aws); len(got) != 0 {
		t.Errorf("kinds filter: %v", got)
	}
	if got := detect(t, map[string]any{"exclude": []any{"aws_access_key", "aws_access_token"}}, aws); len(got) != 0 {
		t.Errorf("exclude: %v", got)
	}
	custom := map[string]any{"gitleaks": false, "custom": []any{
		map[string]any{"kind": "internal_token", "pattern": `itk_[a-z0-9]{8}`, "keywords": []any{"ITK_"}},
		map[string]any{"kind": "legacy", "pattern": `/LEGACY-[0-9]+/i`},
	}}
	if got := detect(t, custom, "itk_ab12cd34 and legacy-42"); len(got) != 2 || got[0] != "internal_token=itk_ab12cd34" || got[1] != "legacy=legacy-42" {
		t.Errorf("custom: %v", got)
	}
	for want, settings := range map[string]map[string]any{
		`unknown secret kind "nope"`:  {"kinds": []any{"nope"}},
		"custom[0]: kind and pattern": {"custom": []any{map[string]any{"kind": "x"}}},
		"custom[0]: error parsing":    {"custom": []any{map[string]any{"kind": "x", "pattern": "("}}},
		"no secret kinds left":        {"gitleaks": false, "kinds": []any{"jwt"}, "exclude": []any{"jwt"}},
		"field bogus not found":       {"bogus": 1},
	} {
		if _, err := newSecrets(settings); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestSecretsUnfoldableAndAllowTargets(t *testing.T) {
	if got := detect(t, nil, "İ AKIA"+strings.ToUpper(pick(16))); len(got) != 1 {
		t.Errorf("unfoldable text: %v", got)
	}
	a := secretAllow{target: "line", regexes: compileAllow(gitleaksAllow{Regexes: []string{"example"}}).regexes}
	if !a.allows("s", "m", "an example line") || a.allows("s", "m", "real") {
		t.Error("line target")
	}
	both := compileAllow(gitleaksAllow{All: true, Target: "match", Regexes: []string{"^x"}, Stopwords: []string{"test"}})
	if both.allows("TESTkey", "y", "") || !both.allows("TESTkey", "xy", "") {
		t.Error("all: regex and stopword must both hold")
	}
	if e := entropy("aaaa"); e != 0 {
		t.Errorf("entropy(aaaa) = %v", e)
	}
	if e := entropy("abcd"); e != 2 {
		t.Errorf("entropy(abcd) = %v", e)
	}
}

func TestSecretsPlaceholders(t *testing.T) {
	for _, text := range []string{
		"OPENAI_API_KEY=sk-xxxxxxxxxxxxxxxxxxxxxxxx",
		"token: ghp_YOUR_TOKEN_HERE_0000000000000000000000",
		"sk-proj-example-key-1234567890abcdefghijkl",
		"export ANTHROPIC_API_KEY=sk-ant-api03-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	} {
		if got := detect(t, map[string]any{"gitleaks": false}, text); len(got) > 0 {
			t.Errorf("%q: placeholder reported as %q", text, got)
		}
	}
	// Real-looking keys still count.
	if got := detect(t, map[string]any{"gitleaks": false}, "sk-proj-"+pick(48)); len(got) != 1 {
		t.Errorf("random key missed: %q", got)
	}
}

// Placeholder filtering must never cost a real key: random keys from the
// smallest alphabet we scan (AWS, 32 characters) are all found.
func TestSecretsRandomKeysNeverPlaceholders(t *testing.T) {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	r := rand.New(rand.NewSource(7))
	impl, _ := newSecrets(map[string]any{"kinds": []any{"aws_access_key"}, "gitleaks": false})
	for i := 0; i < 20000; i++ {
		b := make([]byte, 16)
		for j := range b {
			b[j] = alpha[r.Intn(len(alpha))]
		}
		key, n := "AKIA"+string(b), 0
		impl.(*secrets).Detect("aws_access_key_id = "+key, func(guard.Match) { n++ })
		if n != 1 {
			t.Fatalf("real-looking key %s missed", key)
		}
	}
}
