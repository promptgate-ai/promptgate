// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gemini

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestDecodeResponse(t *testing.T) {
	body := `{"candidates":[{"content":{"role":"model","parts":[
		{"text":"thinking…","thought":true},
		{"text":"It is "},{"text":"sunny."},
		{"functionCall":{"id":"fc1","name":"weather","args":{"city":"Berlin"}}},
		{"functionCall":{"name":"time"}}]},
		"finishReason":"STOP"}],
		"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":30,"thoughtsTokenCount":50,"cachedContentTokenCount":100,"totalTokenCount":200},
		"modelVersion":"gemini-2.5-flash","responseId":"resp-1"}`
	r, err := Upstream{}.DecodeResponse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "resp-1" || r.Model != "gemini-2.5-flash" || r.Stop != llm.StopToolUse || len(r.Parts) != 4 {
		t.Fatalf("%+v", r)
	}
	if r.Parts[0].Text != "It is " || r.Parts[1].Text != "sunny." {
		t.Errorf("text parts: %+v", r.Parts[:2])
	}
	if c := r.Parts[2]; c.Type != llm.PartToolCall || c.ID != "fc1" || c.Name != "weather" || string(c.Args) != `{"city":"Berlin"}` {
		t.Errorf("call: %+v", c)
	}
	if c := r.Parts[3]; !strings.HasPrefix(c.ID, "call_") || string(c.Args) != "{}" {
		t.Errorf("call without id/args: %+v", c)
	}
	want := usage.Usage{Input: 20, Output: 80, CacheRead: 100, Model: "gemini-2.5-flash"}
	if r.Usage != want {
		t.Errorf("usage = %+v, want %+v", r.Usage, want)
	}
}

func TestDecodeStopReasons(t *testing.T) {
	for reason, want := range map[string]llm.StopReason{
		"STOP": llm.StopEnd, "MAX_TOKENS": llm.StopMaxTokens, "SAFETY": llm.StopRefusal,
		"RECITATION": llm.StopRefusal, "PROHIBITED_CONTENT": llm.StopRefusal, "OTHER": llm.StopEnd, "": llm.StopEnd,
	} {
		r, err := Upstream{}.DecodeResponse([]byte(`{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"` + reason + `"}]}`))
		if err != nil || r.Stop != want {
			t.Errorf("%s: %v %v", reason, r.Stop, err)
		}
		if !strings.HasPrefix(r.ID, "gemini-") {
			t.Errorf("generated id = %q", r.ID)
		}
	}
}

func TestDecodeBlockedPrompt(t *testing.T) {
	r, err := Upstream{}.DecodeResponse([]byte(`{"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":9}}`))
	if err != nil || r.Stop != llm.StopRefusal || len(r.Parts) != 0 || r.Usage.Input != 9 {
		t.Errorf("%+v %v", r, err)
	}
	r, _ = Upstream{}.DecodeResponse([]byte(`{}`))
	if r.Stop != llm.StopEnd {
		t.Errorf("empty: %+v", r)
	}
	if _, err := (Upstream{}).DecodeResponse([]byte(`{`)); err == nil {
		t.Error("bad JSON must fail")
	}
}

func TestErrorMessage(t *testing.T) {
	u := Upstream{}
	if m := u.ErrorMessage([]byte(`{"error":{"code":400,"message":"API key not valid.","status":"INVALID_ARGUMENT"}}`)); m != "API key not valid." {
		t.Errorf("%q", m)
	}
	if m := u.ErrorMessage([]byte("  upstream exploded \n")); m != "upstream exploded" {
		t.Errorf("%q", m)
	}
	if m := u.ErrorMessage([]byte(strings.Repeat("x", 900))); len(m) != maxErrorText {
		t.Errorf("len %d", len(m))
	}
}
