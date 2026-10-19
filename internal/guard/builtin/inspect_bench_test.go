// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

// chatBody is a chat request with n user/assistant turns of size bytes.
func chatBody(turns, size int) []byte {
	var msgs []map[string]string
	text := strings.Repeat("The quick brown fox jumps over the lazy dog. ", size/45+1)[:size]
	for i := 0; i < turns; i++ {
		msgs = append(msgs, map[string]string{"role": "user", "content": text},
			map[string]string{"role": "assistant", "content": text})
	}
	b, _ := json.Marshal(map[string]any{"model": "gpt-4o", "messages": msgs})
	return b
}

var benchRules = config.GuardRules{
	"keywords": {"words": []any{"falcon", "project x", "confidential"}},
	"length":   {"max_chars": 10_000_000},
}

func benchInspect(b *testing.B, body []byte) { benchRulesInspect(b, benchRules, body) }

func benchRulesInspect(b *testing.B, rules config.GuardRules, body []byte) {
	set, err := guard.Build(rules)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := set.Inspect(body, &guard.Request{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkInspect2KB(b *testing.B)   { benchInspect(b, chatBody(1, 1000)) }
func BenchmarkInspect200KB(b *testing.B) { benchInspect(b, chatBody(20, 5000)) }

var secretRules = config.GuardRules{"secrets": {}}

func BenchmarkSecrets2KB(b *testing.B)   { benchRulesInspect(b, secretRules, chatBody(1, 1000)) }
func BenchmarkSecrets200KB(b *testing.B) { benchRulesInspect(b, secretRules, chatBody(20, 5000)) }

// codeBody is agent traffic: source code full of words like token,
// secret and password, which wake many rules' keyword prefilters.
func codeBody(kb int) []byte {
	snippet := `func connect(cfg Config) error {
	token := os.Getenv("API_TOKEN") // the secret comes from the environment
	client := github.NewClient(token, aws.Region("eu-central-1"))
	password := cfg.Password
	if err := slack.Post(cfg.Webhook, "deploy done"); err != nil { return err }
	return db.Open("postgres://app@localhost/app?sslmode=disable", password)
}
`
	text := strings.Repeat(snippet, kb*1024/len(snippet)+1)[:kb*1024]
	b, _ := json.Marshal(map[string]any{"model": "m", "messages": []map[string]string{{"role": "tool", "content": text}}})
	return b
}

func BenchmarkSecretsCode2KB(b *testing.B)   { benchRulesInspect(b, secretRules, codeBody(2)) }
func BenchmarkSecretsCode200KB(b *testing.B) { benchRulesInspect(b, secretRules, codeBody(200)) }

var piiRules = config.GuardRules{"pii": {}}

func BenchmarkPII2KB(b *testing.B)       { benchRulesInspect(b, piiRules, chatBody(1, 1000)) }
func BenchmarkPII200KB(b *testing.B)     { benchRulesInspect(b, piiRules, chatBody(20, 5000)) }
func BenchmarkPIICode200KB(b *testing.B) { benchRulesInspect(b, piiRules, codeBody(200)) }

var injectionRules = config.GuardRules{"prompt_injection": {"roles": []any{"user", "assistant", "tool"}}}

func BenchmarkInjection2KB(b *testing.B) { benchRulesInspect(b, injectionRules, chatBody(1, 1000)) }

// BenchmarkInjectionUser2KB is the default: user content only.
func BenchmarkInjectionUser2KB(b *testing.B) {
	benchRulesInspect(b, config.GuardRules{"prompt_injection": {}}, chatBody(1, 2000))
}
func BenchmarkInjection200KB(b *testing.B)     { benchRulesInspect(b, injectionRules, chatBody(20, 5000)) }
func BenchmarkInjectionCode200KB(b *testing.B) { benchRulesInspect(b, injectionRules, codeBody(200)) }
