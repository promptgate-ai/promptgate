// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package anthropic

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

type ev struct {
	name string
	data map[string]any
}

func events(t *testing.T, b []byte) []ev {
	t.Helper()
	var out []ev
	var p sse.Parser
	fn := func(e sse.Event) error {
		var m map[string]any
		if err := json.Unmarshal(e.Data, &m); err != nil {
			return err
		}
		if m["type"] != e.Name {
			t.Errorf("event %s has type %v", e.Name, m["type"])
		}
		out = append(out, ev{e.Name, m})
		return nil
	}
	if err := p.Feed(b, fn); err != nil {
		t.Fatal(err)
	}
	if err := p.Flush(fn); err != nil {
		t.Fatal(err)
	}
	return out
}

func names(evs []ev) string {
	n := make([]string, len(evs))
	for i, e := range evs {
		n[i] = e.name
	}
	return strings.Join(n, " ")
}

func write(t *testing.T, w llm.StreamWriter, ds ...llm.Delta) {
	t.Helper()
	for _, d := range ds {
		if err := w.Write(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestStreamSequence(t *testing.T) {
	var b bytes.Buffer
	w := Client{}.NewStreamWriter(&b, &llm.Request{Model: "alias"})
	write(t, w,
		llm.Delta{Kind: llm.DeltaStart, ID: "msg_9", Model: "gpt-4o"},
		llm.Delta{Kind: llm.DeltaText, Text: ""}, // ignored
		llm.Delta{Kind: llm.DeltaText, Text: "Hel"},
		llm.Delta{Kind: llm.DeltaText, Text: "lo"},
		llm.Delta{Kind: llm.DeltaToolStart, Index: 0, ID: "t1", Name: "f"},
		llm.Delta{Kind: llm.DeltaToolArgs, Index: 0, Text: `{"a":`},
		llm.Delta{Kind: llm.DeltaToolArgs, Index: 0, Text: `1}`},
		llm.Delta{Kind: llm.DeltaToolArgs, Index: 5, Text: `{}`}, // unknown call: ignored
		llm.Delta{Kind: llm.DeltaToolArgs, Index: 0, Text: ``},   // empty: ignored
		llm.Delta{Kind: llm.DeltaToolStart, Index: 1, Name: "g"},
		llm.Delta{Kind: llm.DeltaText, Text: "done"},
		llm.Delta{Kind: llm.DeltaStop, Stop: llm.StopToolUse},
		llm.Delta{Kind: llm.DeltaUsage, Usage: usage.Usage{Input: 7, Output: 3, CacheRead: 2}},
	)
	evs := events(t, b.Bytes())
	want := "message_start content_block_start content_block_delta content_block_delta content_block_stop " +
		"content_block_start content_block_delta content_block_delta content_block_stop " +
		"content_block_start content_block_stop content_block_start content_block_delta content_block_stop " +
		"message_delta message_stop"
	if got := names(evs); got != want {
		t.Fatalf("events:\n%s\nwant\n%s", got, want)
	}
	msg := evs[0].data["message"].(map[string]any)
	if msg["id"] != "msg_9" || msg["model"] != "gpt-4o" || msg["role"] != "assistant" || len(msg["content"].([]any)) != 0 {
		t.Errorf("message_start = %v", msg)
	}
	idx := func(i int) float64 { return evs[i].data["index"].(float64) }
	if idx(1) != 0 || idx(5) != 1 || idx(9) != 2 || idx(11) != 3 || idx(13) != 3 {
		t.Errorf("block indices wrong: %v", evs)
	}
	if cb := evs[1].data["content_block"].(map[string]any); cb["type"] != "text" || cb["text"] != "" {
		t.Errorf("text block = %v", cb)
	}
	if cb := evs[5].data["content_block"].(map[string]any); cb["type"] != "tool_use" || cb["id"] != "t1" || cb["name"] != "f" {
		t.Errorf("tool block = %v", cb)
	}
	if cb := evs[9].data["content_block"].(map[string]any); !strings.HasPrefix(cb["id"].(string), "toolu_") {
		t.Errorf("missing tool id must be generated: %v", cb)
	}
	if d := evs[6].data["delta"].(map[string]any); d["type"] != "input_json_delta" || d["partial_json"] != `{"a":` {
		t.Errorf("args delta = %v", d)
	}
	if d := evs[2].data["delta"].(map[string]any); d["type"] != "text_delta" || d["text"] != "Hel" {
		t.Errorf("text delta = %v", d)
	}
	md := evs[14].data
	if md["delta"].(map[string]any)["stop_reason"] != "tool_use" {
		t.Errorf("message_delta = %v", md)
	}
	if u := md["usage"].(map[string]any); u["input_tokens"] != 7.0 || u["output_tokens"] != 3.0 || u["cache_read_input_tokens"] != 2.0 {
		t.Errorf("usage = %v", u)
	}
}

func TestStreamEmpty(t *testing.T) {
	var b bytes.Buffer
	write(t, Client{}.NewStreamWriter(&b, &llm.Request{Model: "claude-x"}))
	evs := events(t, b.Bytes())
	if names(evs) != "message_start message_delta message_stop" {
		t.Fatalf("events: %s", names(evs))
	}
	msg := evs[0].data["message"].(map[string]any)
	if msg["model"] != "claude-x" || !strings.HasPrefix(msg["id"].(string), "msg_") {
		t.Errorf("start = %v", msg)
	}
	if evs[1].data["delta"].(map[string]any)["stop_reason"] != "end_turn" {
		t.Errorf("delta = %v", evs[1].data)
	}
}

func TestStreamStartOnce(t *testing.T) {
	var b bytes.Buffer
	write(t, Client{}.NewStreamWriter(&b, &llm.Request{}),
		llm.Delta{Kind: llm.DeltaText, Text: "a"}, // opens the message lazily
		llm.Delta{Kind: llm.DeltaStart, ID: "late", Model: "m"})
	if got := names(events(t, b.Bytes())); strings.Count(got, "message_start") != 1 {
		t.Errorf("events: %s", got)
	}
}

type failAfter struct{ n int }

func (f *failAfter) Write(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("gone")
	}
	f.n--
	return len(p), nil
}

func TestStreamWriteErrors(t *testing.T) {
	deltas := []llm.Delta{{Kind: llm.DeltaStart}, {Kind: llm.DeltaText, Text: "x"},
		{Kind: llm.DeltaToolStart, Name: "f"}, {Kind: llm.DeltaToolArgs, Text: "{}"}}
	// Fail at every write position: the error must surface, never panic.
	for n := 0; n < 12; n++ {
		w := Client{}.NewStreamWriter(&failAfter{n: n}, &llm.Request{})
		var err error
		for _, d := range deltas {
			if err = w.Write(d); err != nil {
				break
			}
		}
		if err == nil {
			err = w.Close()
		}
		if err == nil && n < 9 {
			t.Errorf("n=%d: error lost", n)
		}
	}
}
