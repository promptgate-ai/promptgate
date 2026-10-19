// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package restore

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

func vault(pairs ...string) *guard.Vault {
	v := &guard.Vault{}
	for i := 0; i < len(pairs); i += 2 {
		v.Token(pairs[i], pairs[i+1])
	}
	return v
}

var testVault = vault("email", "ana@firma.de", "phone", `+49 "30" 123`, "email", "bo@x.io")

// restored is what a model answer should read like after restoring.
func restored(s string) string {
	return strings.NewReplacer("[[EMAIL_001]]", "ana@firma.de", "[[PHONE_001]]", `+49 "30" 123`, "[[EMAIL_002]]", "bo@x.io").Replace(s)
}

// run writes body in chunks cut at the given offsets.
func run(t *testing.T, v *guard.Vault, contentType, body string, cuts []int) string {
	t.Helper()
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", contentType)
	rec.Header().Set("Content-Length", "123")
	w := NewWriter(rec, v)
	w.WriteHeader(http.StatusOK)
	last := 0
	for _, c := range append(cuts, len(body)) {
		if _, err := w.Write([]byte(body[last:c])); err != nil {
			t.Fatal(err)
		}
		last = c
	}
	if err := w.(*Writer).Close(); err != nil {
		t.Fatal(err)
	}
	if rec.Header().Get("Content-Length") != "" {
		t.Error("Content-Length must be dropped")
	}
	return rec.Body.String()
}

func randomCuts(r *rand.Rand, n int) []int {
	var cuts []int
	for i := 1; i < n; i++ {
		if r.Intn(4) == 0 {
			cuts = append(cuts, i)
		}
	}
	return cuts
}

func TestPlainBody(t *testing.T) {
	answer := `{"choices":[{"message":{"content":"Mail [[EMAIL_001]] or call [[PHONE_001]]; [[EMAIL_009]] and [ [[x]] [[EMAIL_002]]"}}]}`
	want := strings.Replace(restored(answer), `+49 "30" 123`, `+49 \"30\" 123`, 1)
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		if got := run(t, testVault, "application/json", answer, randomCuts(r, len(answer))); got != want {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
	}
	// A body ending in a token start keeps it.
	if got := run(t, testVault, "application/json", "x [[EMAIL_00", []int{5}); got != "x [[EMAIL_00" {
		t.Errorf("tail: %q", got)
	}
}

// openAIStream renders deltas as chat completion chunks, with a ping
// event and a role-only chunk between, and CRLF framing when asked.
func openAIStream(deltas []string, crlf bool) string {
	sep := "\n\n"
	if crlf {
		sep = "\r\n\r\n"
	}
	var b strings.Builder
	b.WriteString(`data: {"choices":[{"delta":{"role":"assistant"}}]}` + sep)
	for i, d := range deltas {
		q, _ := json.Marshal(d)
		b.WriteString(`data: {"id":"c1","choices":[{"index":0,"delta":{"content":` + string(q) + `}}]}` + sep)
		if i%3 == 1 {
			b.WriteString(": ping" + sep)
		}
	}
	b.WriteString("data: [DONE]" + sep)
	return b.String()
}

// text joins the delta contents of an OpenAI stream.
func text(t *testing.T, stream string) string {
	t.Helper()
	var out strings.Builder
	for _, line := range strings.Split(strings.ReplaceAll(stream, "\r", ""), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var c struct {
			Choices []struct {
				Delta struct{ Content string } `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &c); err != nil {
			t.Fatalf("bad event %q: %v", data, err)
		}
		out.WriteString(c.Choices[0].Delta.Content)
	}
	return out.String()
}

func TestStreamSplitsTokensAnywhere(t *testing.T) {
	answers := []string{
		"Hi [[EMAIL_001]], call [[PHONE_001]] now.",
		"[[EMAIL_001]][[EMAIL_002]]",
		"Links [like this] and [[not a token]] and [[EMAIL_00 stay; [ alone.",
		"ends with [[EMAIL_001]",
		"ends with [",
	}
	r := rand.New(rand.NewSource(2))
	for _, answer := range answers {
		for i := 0; i < 200; i++ {
			// Split the answer into deltas at random, often one byte each.
			var deltas []string
			for rest := answer; rest != ""; {
				n := 1 + r.Intn(min(len(rest), 6))
				deltas = append(deltas, rest[:n])
				rest = rest[n:]
			}
			stream := openAIStream(deltas, i%2 == 1)
			out := run(t, testVault, "text/event-stream", stream, randomCuts(r, len(stream)))
			if got := text(t, out); got != restored(answer) {
				t.Fatalf("%q in %q:\n got %q\nwant %q", answer, deltas, got, restored(answer))
			}
			if !strings.HasSuffix(out, "data: [DONE]\n\n") && !strings.HasSuffix(out, "data: [DONE]\r\n\r\n") {
				t.Fatalf("stream end lost: %q", out[max(0, len(out)-40):])
			}
		}
	}
}

func TestStreamKeysAndLimits(t *testing.T) {
	// The continuation is the next string under the same key: an
	// Anthropic text delta, not the event type in between.
	stream := "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"to [[EMA\"}}\n\n" +
		"event: ping\ndata: {\"type\":\"ping\"}\n\n" +
		"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"IL_001]]!\"}}\n\n"
	out := run(t, testVault, "text/event-stream", stream, nil)
	if !strings.Contains(out, `"text":"to "`) || !strings.Contains(out, `"text":"ana@firma.de!"`) || strings.Index(out, "ping") > strings.Index(out, "ana@") {
		t.Errorf("anthropic: %s", out)
	}
	// Tool-call arguments are JSON inside a JSON string, streamed in
	// pieces under "arguments".
	call := func(args string) string {
		q, _ := json.Marshal(args)
		return `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":` + string(q) + `}}]}}]}` + "\n\n"
	}
	out = run(t, testVault, "text/event-stream", call(`{"to":"[[EM`)+call(`AIL_002]]","cc":"[[EMAIL_001]]"}`), nil)
	if !strings.Contains(out, `"arguments":"{\"to\":\""`) || !strings.Contains(out, `"arguments":"bo@x.io\",\"cc\":\"ana@firma.de\"}"`) {
		t.Errorf("tool call: %s", out)
	}
	// A start never continued is sent after maxHeld events, unchanged.
	var b strings.Builder
	b.WriteString(`data: {"text":"a [["}` + "\n\n")
	for range maxHeld + 1 {
		b.WriteString(`data: {"other":1}` + "\n\n")
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "text/event-stream")
	w := NewWriter(rec, testVault)
	_, _ = w.Write([]byte(b.String()))
	if !strings.Contains(rec.Body.String(), `"text":"a [["`) {
		t.Error("held events must go out after maxHeld")
	}
	// An unterminated last event is still restored on Close.
	if out := run(t, testVault, "text/event-stream", `data: {"text":"[[EMAIL_002]]"}`, nil); out != `data: {"text":"bo@x.io"}` {
		t.Errorf("unterminated: %q", out)
	}
}

func TestWriterBasics(t *testing.T) {
	rec := httptest.NewRecorder()
	if NewWriter(rec, nil) != http.ResponseWriter(rec) || NewWriter(rec, &guard.Vault{}) != http.ResponseWriter(rec) {
		t.Error("an empty vault must not wrap")
	}
	w := NewWriter(rec, testVault).(*Writer)
	if w.Unwrap() != rec || w.Header() == nil {
		t.Error("Unwrap/Header")
	}
	_, _ = w.Write([]byte("[[PHONE_001]]")) // implicit 200
	w.WriteHeader(http.StatusTeapot)        // ignored once started
	w.Flush()
	_ = w.Close()
	if rec.Code != http.StatusOK || rec.Body.String() != `+49 \"30\" 123` || !rec.Flushed {
		t.Errorf("%d %q", rec.Code, rec.Body.String())
	}
}

// gone is a client that went away.
type gone struct{ *httptest.ResponseRecorder }

func (gone) Write([]byte) (int, error) { return 0, http.ErrHandlerTimeout }

func TestClientGone(t *testing.T) {
	for _, ct := range []string{"application/json", "text/event-stream"} {
		rec := gone{httptest.NewRecorder()}
		rec.Header().Set("Content-Type", ct)
		w := NewWriter(rec, testVault)
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("data: {\"text\":\"x\"}\n\n")); err == nil {
			t.Errorf("%s: write error lost", ct)
		}
	}
	// Errors while releasing held events surface too.
	rec := gone{httptest.NewRecorder()}
	rec.Header().Set("Content-Type", "text/event-stream")
	w := NewWriter(rec, testVault)
	_, _ = w.Write([]byte("data: {\"text\":\"[[\"}\n\n"))
	if err := w.(*Writer).Close(); err == nil {
		t.Error("close error lost")
	}
}

func TestScanStrings(t *testing.T) {
	var got []string
	scanStrings([]byte(`{"a":"x\"[[","b" : ["y","z\\"],"c":"unterminated`), func(k []byte, s, e int) bool {
		got = append(got, string(k)+"="+`{"a":"x\"[[","b" : ["y","z\\"],"c":"unterminated`[s:e])
		return true
	})
	if strings.Join(got, "|") != `a=x\"[[|b=y|b=z\\` {
		t.Errorf("%q", got)
	}
}
