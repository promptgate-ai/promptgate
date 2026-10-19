// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"strings"
	"testing"
)

// seen collects "role:text" for every content string.
func seen(t *testing.T, doc string) []string {
	t.Helper()
	var got []string
	out, err := walk([]byte(doc), func(s, role string) (string, bool) {
		got = append(got, role+":"+s)
		return "", false
	}, nil)
	if err != nil {
		t.Fatalf("walk(%s): %v", doc, err)
	}
	if string(out) != doc {
		t.Errorf("unchanged doc altered: %s", out)
	}
	return got
}

func same(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestWalkOpenAIChat(t *testing.T) {
	same(t, seen(t, `{"model":"gpt","messages":[
		{"role":"system","content":"sys"},
		{"role":"developer","content":"dev"},
		{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"f","arguments":"{\"a\":1}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":"result"}],
		"tools":[{"type":"function","function":{"name":"f","description":"secret desc"}}],
		"tool_choice":"auto","metadata":{"k":"v"},"stream":true,"temperature":0.5}`),
		"system:sys", "system:dev", "user:hi", "assistant:f", `assistant:{"a":1}`, "tool:result")
}

func TestWalkAnthropic(t *testing.T) {
	same(t, seen(t, `{"model":"claude","system":"top","messages":[
		{"role":"user","content":[
			{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"out"}]},
			{"type":"text","text":"q","cache_control":{"type":"ephemeral"}},
			{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]},
		{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"g","input":{"city":"Berlin"}}]}]}`),
		"system:top", "tool:out", "user:q", "assistant:g", "assistant:Berlin")
	same(t, seen(t, `{"system":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}`), "system:a", "system:b")
	// "system" below the top level is just a field.
	same(t, seen(t, `{"messages":[{"role":"user","system":"x"}]}`), "user:x")
}

func TestWalkResponsesAndOthers(t *testing.T) {
	same(t, seen(t, `{"instructions":"be nice","input":"hello"}`), "system:be nice", "user:hello")
	same(t, seen(t, `{"input":[{"role":"user","content":[{"type":"input_text","text":"u"}]},
		{"type":"function_call_output","call_id":"c","output":"tool says"},
		{"role":"assistant","content":"a"}]}`), "user:u", "tool:tool says", "assistant:a")
	same(t, seen(t, `{"model":"e","input":["one","two"],"encoding_format":"float"}`), "user:one", "user:two")
	same(t, seen(t, `{"prompt":"complete me","n":1,"echo":false,"x":null}`), "user:complete me")
	same(t, seen(t, `{"messages":[{"role":"model","content":"m"},{"role":"function","content":"f"},{"role":"other","content":"o"}]}`),
		"assistant:m", "tool:f", "user:o")
	same(t, seen(t, " \n{ \"a\" : [ \"x\" , \"y\" ] , \"b\" : { } , \"c\" : [ ] } \n"), "user:x", "user:y")
	same(t, seen(t, `"bare"`), "user:bare")
	same(t, seen(t, `{"a":"esc\"aped\nä"}`), "user:esc\"aped\nä")
}

func TestWalkRoleAfterContent(t *testing.T) {
	// Sorted keys put content first; the role still applies.
	same(t, seen(t, `{"messages":[{"content":"q","role":"user"},{"content":"a","role":"assistant"},
		{"content":"r","role":"tool","tool_call_id":"c"}],"model":"m"}`), "user:q", "assistant:a", "tool:r")
	same(t, seen(t, `{"input":[{"call_id":"c","output":"o","type":"function_call_output"}]}`), "tool:o")
	same(t, seen(t, `{"contents":[{"parts":[{"text":"m"}],"role":"model"}]}`), "assistant:m")
	// A broken object is reported by the main pass, not the lookahead.
	for _, doc := range []string{`{"messages":[{"content":"x","role"}]}`, `{"messages":[{"content":"x",1}]}`, `{"messages":[{"content":}]}`} {
		if _, err := walk([]byte(doc), func(string, string) (string, bool) { return "", false }, nil); err == nil {
			t.Errorf("walk(%q): want syntax error", doc)
		}
	}
}

func TestWalkReplace(t *testing.T) {
	doc := `{"model":"m","messages":[{"role":"user","content":"keep"},{"role":"user","content":"swap me"}],"z":1}`
	out, err := walk([]byte(doc), func(s, _ string) (string, bool) {
		if s == "swap me" {
			return "new \"quoted\"\nline ü", true
		}
		return "", false
	}, nil)
	want := `{"model":"m","messages":[{"role":"user","content":"keep"},{"role":"user","content":"new \"quoted\"\nline ü"}],"z":1}`
	if err != nil || string(out) != want {
		t.Fatalf("%s %v", out, err)
	}
	// An unchanged document is returned as is, not copied.
	in := []byte(doc)
	out, _ = walk(in, func(string, string) (string, bool) { return "", false }, nil)
	if &out[0] != &in[0] {
		t.Error("unchanged document was copied")
	}
}

func TestWalkSyntaxErrors(t *testing.T) {
	// Skipped values aren't decoded, so a bad escape there is left for the
	// provider to reject; the role simply isn't recognised.
	same(t, seen(t, `{"role":"bad\escape","content":"x"}`), "user:x")
	for _, doc := range []string{`{"type":"unterminated`, ``, `{`, `{"a":"x"`, `{"a":"x",}`, `{"a":}`, `{"a" "x"}`, `{"a":"\x"}`,
		`{"a":1} x`, `{"a":"unterminated}`, `["a",]`, `[1 2]`, `{1:2}`, `{"a":1 "b":2}`, `{"\q":1}`} {
		if _, err := walk([]byte(doc), func(string, string) (string, bool) { return "", false }, nil); err == nil {
			t.Errorf("walk(%q): want syntax error", doc)
		}
	}
}
