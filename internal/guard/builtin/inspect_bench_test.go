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

func benchInspect(b *testing.B, body []byte) {
	set, err := guard.Build(config.GuardRules{
		"keywords": {"words": []any{"falcon", "project x", "confidential"}},
		"length":   {"max_chars": 10_000_000},
	})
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
