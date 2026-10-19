// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestTokenSaverTrimsToolResults(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"token_saver": {}}, nil))
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"run the tests"},` +
		`{"role":"tool","tool_call_id":"c","content":"\u001b[32mPASS\u001b[0m   \n\n\n\nok"}]}`
	if res, b := f.do("POST", "/v1/chat/completions", "sk-c", body); res.StatusCode != 200 {
		t.Fatalf("%d %s", res.StatusCode, b)
	}
	if got := f.last().body; !strings.Contains(got, `"content":"PASS\n\nok"`) || !strings.Contains(got, `"content":"run the tests"`) {
		t.Errorf("upstream got %s", got)
	}
	f.mu.Lock()
	e := f.events[len(f.events)-1]
	f.mu.Unlock()
	if e.Saved != 9+5 || e.DrySaved != 0 || e.Guard != "token_saver: trimmed ansi (9 B); token_saver: trimmed whitespace (5 B)" {
		t.Errorf("event: saved %d dry %d guard %q", e.Saved, e.DrySaved, e.Guard)
	}
}
