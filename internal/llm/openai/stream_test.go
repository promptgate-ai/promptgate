// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package openai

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

// read feeds an SSE body through the parser and reader in small chunks.
func read(t *testing.T, body string) []llm.Delta {
	t.Helper()
	var out []llm.Delta
	r := Upstream{}.NewStreamReader()
	var p sse.Parser
	fn := func(ev sse.Event) error { return r.Read(ev, func(d llm.Delta) { out = append(out, d) }) }
	for b := []byte(body); len(b) > 0; {
		n := min(13, len(b))
		if err := p.Feed(b[:n], fn); err != nil {
			t.Fatal(err)
		}
		b = b[n:]
	}
	if err := p.Flush(fn); err != nil {
		t.Fatal(err)
	}
	return out
}

func events(lines ...string) string { return "data: " + strings.Join(lines, "\n\ndata: ") + "\n\n" }

func kinds(ds []llm.Delta) string {
	names := map[llm.DeltaKind]string{llm.DeltaStart: "start", llm.DeltaText: "text", llm.DeltaToolStart: "tool",
		llm.DeltaToolArgs: "args", llm.DeltaStop: "stop", llm.DeltaUsage: "usage"}
	var s []string
	for _, d := range ds {
		s = append(s, names[d.Kind])
	}
	return strings.Join(s, " ")
}

func TestReadStandardStream(t *testing.T) {
	ds := read(t, events(
		`{"id":"c","model":"gpt","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{"content":"Hi"}}]}`,
		`{"id":"c","choices":[{"index":1,"delta":{"content":"other choice"}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","function":{"name":"f","arguments":""}}]}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{}"}}]}}]}`,
		`{"id":"c","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"id":"c","choices":[],"usage":{"prompt_tokens":9,"completion_tokens":2}}`,
		`[DONE]`))
	if got := kinds(ds); got != "start text tool args stop usage" {
		t.Fatalf("kinds = %s", got)
	}
	if ds[0].ID != "c" || ds[0].Model != "gpt" || ds[1].Text != "Hi" || ds[2].ID != "t1" || ds[2].Name != "f" ||
		ds[3].Text != "{}" || ds[4].Stop != llm.StopToolUse || ds[5].Usage != (usage.Usage{Input: 9, Output: 2}) {
		t.Errorf("deltas %+v", ds)
	}
}

func TestReadToolShapes(t *testing.T) {
	// Whole calls at once, all on index 0 with distinct ids.
	ds := read(t, events(
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"f","arguments":"{\"x\":1}"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"b","function":{"name":"g","arguments":"{}"}}]}}]}`))
	if kinds(ds) != "start tool args tool args" || ds[1].Index != 0 || ds[3].Index != 1 || ds[3].ID != "b" || ds[4].Index != 1 {
		t.Errorf("index reuse: %s %+v", kinds(ds), ds)
	}
	// No index at all: an id opens a call, fragments continue the latest.
	ds = read(t, events(
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"id":"a","function":{"name":"f"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"function":{"arguments":"{\"y\""}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"function":{"arguments":":2}"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"id":"b","function":{"name":"g"}}]}}]}`))
	if kinds(ds) != "start tool args args tool" || ds[2].Index != 0 || ds[3].Index != 0 || ds[4].Index != 1 {
		t.Errorf("no index: %s %+v", kinds(ds), ds)
	}
	// Fragments without id or index before any call still open one.
	ds = read(t, events(`{"choices":[{"index":0,"delta":{"tool_calls":[{"function":{"name":"f","arguments":"{}"}}]}}]}`))
	if kinds(ds) != "start tool args" {
		t.Errorf("anonymous: %s", kinds(ds))
	}
	// Two parallel calls with their own indexes, interleaved.
	ds = read(t, events(
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"a","function":{"name":"f"}},{"index":1,"id":"b","function":{"name":"g"}}]}}]}`,
		`{"choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{}"}}]}}]}`))
	if kinds(ds) != "start tool tool args" || ds[3].Index != 1 {
		t.Errorf("parallel: %s %+v", kinds(ds), ds)
	}
}

func TestReadEdgeCases(t *testing.T) {
	if ds := read(t, "data: \n\n: comment\n\ndata: [DONE]\n\n"); len(ds) != 0 {
		t.Errorf("empty and DONE: %+v", ds)
	}
	r := Upstream{}.NewStreamReader()
	if err := r.Read(sse.Event{Data: []byte("{bad")}, func(llm.Delta) {}); err == nil {
		t.Error("bad JSON must fail")
	}
}

func write(t *testing.T, req *llm.Request, ds ...llm.Delta) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	w := Client{}.NewStreamWriter(&buf, req)
	for _, d := range ds {
		if err := w.Write(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	parts := strings.Split(strings.TrimSpace(buf.String()), "\n\n")
	if parts[len(parts)-1] != "data: [DONE]" {
		t.Fatalf("no [DONE]: %s", buf.String())
	}
	for _, p := range parts[:len(parts)-1] {
		var m map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(p, "data: ")), &m); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		out = append(out, m)
	}
	return out
}

func delta(c map[string]any) map[string]any {
	return c["choices"].([]any)[0].(map[string]any)["delta"].(map[string]any)
}

func TestWriteStream(t *testing.T) {
	cs := write(t, &llm.Request{Model: "alias", StreamUsage: true},
		llm.Delta{Kind: llm.DeltaStart, ID: "id1", Model: "gem"},
		llm.Delta{Kind: llm.DeltaText, Text: "Hi"}, llm.Delta{Kind: llm.DeltaText},
		llm.Delta{Kind: llm.DeltaToolStart, Index: 0, ID: "t", Name: "f"},
		llm.Delta{Kind: llm.DeltaToolArgs, Index: 0, Text: `{"a":1}`},
		llm.Delta{Kind: llm.DeltaStop, Stop: llm.StopToolUse},
		llm.Delta{Kind: llm.DeltaUsage, Usage: usage.Usage{Input: 5, Output: 2}})
	if len(cs) != 6 {
		t.Fatalf("chunks: %v", cs)
	}
	for _, c := range cs {
		if c["id"] != "id1" || c["model"] != "gem" || c["object"] != "chat.completion.chunk" {
			t.Errorf("envelope: %v", c)
		}
	}
	if d := delta(cs[0]); d["role"] != "assistant" || d["content"] != "" {
		t.Errorf("start: %v", d)
	}
	if delta(cs[1])["content"] != "Hi" {
		t.Errorf("text: %v", cs[1])
	}
	tc := delta(cs[2])["tool_calls"].([]any)[0].(map[string]any)
	if tc["id"] != "t" || tc["type"] != "function" || tc["function"].(map[string]any)["name"] != "f" || tc["index"] != 0.0 {
		t.Errorf("tool start: %v", tc)
	}
	if delta(cs[3])["tool_calls"].([]any)[0].(map[string]any)["function"].(map[string]any)["arguments"] != `{"a":1}` {
		t.Errorf("args: %v", cs[3])
	}
	if cs[4]["choices"].([]any)[0].(map[string]any)["finish_reason"] != "tool_calls" {
		t.Errorf("finish: %v", cs[4])
	}
	if u := cs[5]["usage"].(map[string]any); len(cs[5]["choices"].([]any)) != 0 || u["prompt_tokens"] != 5.0 || u["total_tokens"] != 7.0 {
		t.Errorf("usage chunk: %v", cs[5])
	}
}

func TestWriteStreamLazyStart(t *testing.T) {
	cs := write(t, &llm.Request{Model: "m"}, llm.Delta{Kind: llm.DeltaText, Text: "x"})
	if len(cs) != 3 || delta(cs[0])["role"] != "assistant" || delta(cs[1])["content"] != "x" || cs[0]["model"] != "m" ||
		!strings.HasPrefix(cs[0]["id"].(string), "chatcmpl-") || cs[2]["choices"].([]any)[0].(map[string]any)["finish_reason"] != "stop" {
		t.Errorf("lazy: %v", cs)
	}
	// Nothing at all: start, finish, no usage chunk without StreamUsage.
	if cs := write(t, &llm.Request{}); len(cs) != 2 {
		t.Errorf("empty: %v", cs)
	}
}

// failAfter fails every write after the first n.
type failAfter struct{ n int }

func (f *failAfter) Write(p []byte) (int, error) {
	if f.n == 0 {
		return 0, errors.New("client gone")
	}
	f.n--
	return len(p), nil
}

func TestWriteStreamErrors(t *testing.T) {
	req := &llm.Request{StreamUsage: true}
	for n := 0; n < 4; n++ {
		w := Client{}.NewStreamWriter(&failAfter{n: n}, req)
		werr := w.Write(llm.Delta{Kind: llm.DeltaText, Text: "x"})
		if werr == nil && w.Close() == nil {
			t.Errorf("n=%d: write error swallowed", n)
		}
	}
}
