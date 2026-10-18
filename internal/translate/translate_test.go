// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package translate

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// session translates an Anthropic client to an OpenAI provider.
func session(t *testing.T, stream bool) *Session {
	t.Helper()
	p, ok := Lookup("anthropic", "openai")
	if !ok {
		t.Fatal("anthropic → openai not registered")
	}
	return &Session{Pair: p, Req: &llm.Request{Model: "alias", Stream: stream, MaxTokens: 10,
		Messages: []llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Type: llm.PartText, Text: "hi"}}}}},
		Provider: "openai", Model: "gpt-4o"}
}

// rewrite feeds body in small chunks, as the forwarder would.
func rewrite(t *testing.T, s *Session, status int, contentType, body string) (*httptest.ResponseRecorder, error) {
	t.Helper()
	rec := httptest.NewRecorder()
	h := http.Header{"Content-Type": {contentType}}
	w := s.Rewrite(status, h, rec)
	for len(body) > 0 {
		n := min(7, len(body))
		if _, err := w.Write([]byte(body[:n])); err != nil {
			return rec, err
		}
		body = body[n:]
	}
	return rec, w.Close()
}

func TestLookup(t *testing.T) {
	for _, c := range []struct {
		client, up string
		ok         bool
	}{{"anthropic", "openai", true}, {"openai", "gemini", true}, {"openai", "cohere", true},
		{"anthropic", "openai-compatible", true}, {"soap", "openai", false}, {"anthropic", "soap", false}} {
		if _, ok := Lookup(c.client, c.up); ok != c.ok {
			t.Errorf("Lookup(%s, %s) = %v", c.client, c.up, ok)
		}
	}
}

type badUpstream struct{ llm.Upstream }

func (badUpstream) EncodeRequest(*llm.Request, string) (llm.Call, error) {
	return llm.Call{}, llm.Unsupported("audio", "X")
}

func TestEncode(t *testing.T) {
	s := session(t, true)
	call, err := s.Encode()
	if err != nil || call.Path != "/chat/completions" || !strings.Contains(string(call.Body), `"model":"gpt-4o"`) ||
		!strings.Contains(string(call.Body), `"include_usage":true`) {
		t.Errorf("%+v %v", call, err)
	}
	s.Upstream = badUpstream{s.Upstream}
	if _, err := s.Encode(); err == nil || !errors.Is(err, llm.ErrUnsupported) ||
		err.Error() != "provider openai: audio cannot be translated to X" {
		t.Errorf("err = %v", err)
	}
}

func TestErrorAnswer(t *testing.T) {
	rec, err := rewrite(t, session(t, false), 429, "application/json", `{"error":{"message":"Slow down"}}`)
	if err != nil || rec.Code != 429 || rec.Header().Get("Content-Type") != "application/json" ||
		!strings.Contains(rec.Body.String(), `"rate_limit_error"`) || !strings.Contains(rec.Body.String(), "provider openai: Slow down") {
		t.Errorf("%d %s %v", rec.Code, rec.Body, err)
	}
	rec, _ = rewrite(t, session(t, true), 503, "text/plain", "")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "provider openai: Service Unavailable") {
		t.Errorf("empty error: %d %s", rec.Code, rec.Body)
	}
}

const answer = `{"id":"c1","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"Hello"}}],
	"usage":{"prompt_tokens":9,"completion_tokens":2}}`

func TestBufferedAnswer(t *testing.T) {
	s := session(t, false)
	rec, err := rewrite(t, s, 200, "application/json", answer)
	var m struct {
		Model   string
		Content []struct{ Text string }
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if err != nil || rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json" ||
		m.Model != "gpt-4o" || len(m.Content) != 1 || m.Content[0].Text != "Hello" {
		t.Fatalf("%d %s %v", rec.Code, rec.Body, err)
	}
	if u := s.Tap().Usage(); u.Input != 9 || u.Output != 2 || u.Model != "gpt-4o" {
		t.Errorf("usage %+v", u)
	}
}

func TestUnreadableAnswer(t *testing.T) {
	rec, err := rewrite(t, session(t, false), 200, "application/json", `<html>oops</html>`)
	if err != nil || rec.Code != 502 || !strings.Contains(rec.Body.String(), "provider openai sent an unreadable answer") {
		t.Errorf("%d %s %v", rec.Code, rec.Body, err)
	}
}

func TestOversizedAnswer(t *testing.T) {
	var b buffer
	b.write(make([]byte, maxAnswer), maxAnswer)
	b.write([]byte("x"), maxAnswer)
	if !b.over || b.buf.Len() != maxAnswer {
		t.Fatalf("over=%v len=%d", b.over, b.buf.Len())
	}
	rec := httptest.NewRecorder()
	body := &answerBody{s: session(t, false), status: 200, w: rec, buffer: buffer{over: true}}
	if _, err := body.Write([]byte("more")); err != nil {
		t.Fatal(err)
	}
	if err := body.Close(); err != nil || rec.Code != 502 || !strings.Contains(rec.Body.String(), "over 32 MiB") {
		t.Errorf("%d %s %v", rec.Code, rec.Body, err)
	}
}

// eventNames parses an SSE body into its event names.
func eventNames(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	var p sse.Parser
	fn := func(e sse.Event) error { out = append(out, e.Name); return nil }
	if err := p.Feed([]byte(body), fn); err != nil {
		t.Fatal(err)
	}
	_ = p.Flush(fn)
	return out
}

func TestStreamRequestJSONAnswer(t *testing.T) {
	s := session(t, true)
	rec, err := rewrite(t, s, 200, "application/json", answer)
	names := strings.Join(eventNames(t, rec.Body.String()), " ")
	if err != nil || rec.Header().Get("Content-Type") != "text/event-stream" || names !=
		"message_start content_block_start content_block_delta content_block_stop message_delta message_stop" {
		t.Fatalf("%v %s\n%s", err, names, rec.Body)
	}
	if u := s.Tap().Usage(); u.Input != 9 || u.Output != 2 {
		t.Errorf("usage %+v", u)
	}
}

const chunks = "data: {\"id\":\"c\",\"model\":\"gpt-4o-2024\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hi\"}}]}\n\n" +
	"data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: {\"id\":\"c\",\"choices\":[],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":1}}\n\n" +
	"data: [DONE]\n\n"

func TestStream(t *testing.T) {
	s := session(t, true)
	rec, err := rewrite(t, s, 200, "text/event-stream; charset=utf-8", chunks)
	names := strings.Join(eventNames(t, rec.Body.String()), " ")
	if err != nil || rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-cache" || !rec.Flushed || names !=
		"message_start content_block_start content_block_delta content_block_stop message_delta message_stop" {
		t.Fatalf("%v %d %s\n%s", err, rec.Code, names, rec.Body)
	}
	// The usage event has no model; the one from the first chunk is kept.
	if u := s.Tap().Usage(); u.Input != 4 || u.Output != 1 || u.Model != "gpt-4o-2024" {
		t.Errorf("usage %+v", u)
	}
}

func TestStreamReadError(t *testing.T) {
	_, err := rewrite(t, session(t, true), 200, "text/event-stream", "data: {not json\n\n")
	if err == nil {
		t.Error("malformed provider event must fail the stream")
	}
	_, err = rewrite(t, session(t, true), 200, "text/event-stream", "data: {not json")
	if err == nil {
		t.Error("malformed trailing event must fail on Close")
	}
}

// brokenWriter fails writing, as when the client disconnects.
type brokenWriter struct{ httptest.ResponseRecorder }

func (b *brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestStreamClientGone(t *testing.T) {
	s := session(t, true)
	w := s.Rewrite(200, http.Header{"Content-Type": {"text/event-stream"}}, &brokenWriter{*httptest.NewRecorder()})
	if _, err := w.Write([]byte(chunks)); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("write error = %v", err)
	}
	// Translation stops there: the forwarder abandons the provider call.
	if u := s.Tap().Usage(); u.Model != "gpt-4o-2024" || u.Input != 0 {
		t.Errorf("usage %+v", u)
	}
}

func TestReplayAndObserve(t *testing.T) {
	var got []llm.Delta
	replay(&llm.Response{ID: "r", Model: "m", Stop: llm.StopToolUse, Usage: usage.Usage{Output: 3},
		Parts: []llm.Part{{Type: llm.PartText, Text: "a"}, {Type: llm.PartToolCall, ID: "t", Name: "f"},
			{Type: llm.PartToolCall, ID: "u", Name: "g", Args: []byte(`{"x":1}`)}}},
		func(d llm.Delta) { got = append(got, d) })
	if len(got) != 8 || got[3].Text != "{}" || got[5].Index != 1 || got[5].Text != `{"x":1}` || got[6].Stop != llm.StopToolUse {
		t.Errorf("replay = %+v", got)
	}
	s := &Session{}
	s.observe(llm.Delta{Kind: llm.DeltaUsage, Usage: usage.Usage{Input: 1, Model: "x"}})
	s.observe(llm.Delta{Kind: llm.DeltaStart, Model: ""})
	if u := s.Tap().Usage(); u.Model != "x" || u.Input != 1 {
		t.Errorf("tap %+v", u)
	}
}
