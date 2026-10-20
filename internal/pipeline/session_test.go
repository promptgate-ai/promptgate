// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func (s *answerer) send(t *testing.T, path, body string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest("POST", s.gw.URL+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-client")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func contents(t *testing.T, body string) []string {
	var out []string
	for _, m := range messagesOf(t, body) {
		c, _ := json.Marshal(m["content"])
		out = append(out, m["role"].(string)+":"+strings.Trim(string(c), `"`))
	}
	return out
}

func sessionEndpoints() map[string]config.Endpoint {
	return map[string]config.Endpoint{
		"tutor": {Model: "openai:m", System: "Teach {{ topic }}.", Template: "{{ q }}",
			Variables: map[string]config.Variable{"topic": {}, "q": {Type: config.VarText}},
			Sessions:  &config.EndpointSessions{MaxMessages: 4}},
		"chat":  {Model: "anthropic:c", Sessions: &config.EndpointSessions{Overflow: "reject", MaxMessages: 2}},
		"plain": {Model: "openai:m"},
	}
}

func TestSessionsCarryHistory(t *testing.T) {
	s := newAnswerer(t, sessionEndpoints(), "one", "two", "three")
	res, _ := s.send(t, "/gw/tutor", `{"variables":{"topic":"Go","q":"What is a slice?"}}`)
	id := res.Header.Get(SessionHeader)
	if res.StatusCode != 200 || len(id) != 24 {
		t.Fatalf("%d %q", res.StatusCode, id)
	}
	// The id travels in the body this time, streamed: the answer still
	// joins the session.
	res, _ = s.send(t, "/gw/tutor", `{"variables":{"topic":"Go","q":"And a map?"},"session_id":"`+id+`","stream":true}`)
	if res.StatusCode != 200 || res.Header.Get(SessionHeader) != id || strings.Contains(s.bodies[1], "session_id") {
		t.Fatalf("second: %d %s", res.StatusCode, s.bodies[1])
	}
	want := "system:Teach Go.|user:What is a slice?|assistant:one|user:And a map?"
	if got := strings.Join(contents(t, s.bodies[1]), "|"); got != want {
		t.Errorf("history:\n got %s\nwant %s", got, want)
	}
	s.send(t, "/gw/tutor", `{"variables":{"topic":"Go","q":"Channels?"}}`, SessionHeader, id)
	// max_messages 4: the oldest turn made room for the new question.
	want = "system:Teach Go.|user:And a map?|assistant:two|user:Channels?"
	if got := strings.Join(contents(t, s.bodies[2]), "|"); got != want {
		t.Errorf("trimmed:\n got %s\nwant %s", got, want)
	}
	if s.events[2].Extras().Session != id || s.events[0].Extras().Session != id {
		t.Errorf("events: %+v", s.events)
	}
}

func TestSessionRefusals(t *testing.T) {
	s := newAnswerer(t, sessionEndpoints(), "a", "b")
	res, _ := s.send(t, "/v1/messages", `{"model":"endpoint:chat","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`)
	id := res.Header.Get(SessionHeader)
	for _, c := range []struct {
		path, body string
		hdr        []string
		status     int
		want       string
	}{
		{"/v1/messages", `{"model":"endpoint:chat","max_tokens":5,"messages":[{"role":"user","content":"again"}]}`,
			[]string{SessionHeader, id}, 409, "is full"},
		{"/gw/chat", `{"messages":[{"role":"user","content":"x"}]}`, []string{SessionHeader, id}, 404, "no session"},
		{"/gw/tutor", `{"variables":{"topic":"a","q":"b"}}`, []string{SessionHeader, "s_AAAAAAAAAAAAAAAAAAAAAA"}, 404, "no session"},
		{"/gw/tutor", `{"variables":{"topic":"a","q":"b"}}`, []string{SessionHeader, "nonsense"}, 404, "no session"},
		{"/gw/plain", `{"messages":[{"role":"user","content":"x"}],"session_id":"` + id + `"}`, nil, 400, "keeps no sessions"},
	} {
		res, body := s.send(t, c.path, c.body, c.hdr...)
		if res.StatusCode != c.status || !strings.Contains(body, c.want) {
			t.Errorf("%s %s: %d %s", c.path, c.body, res.StatusCode, body)
		}
	}
}

// The session keeps what the provider saw: masked values stay masked.
func TestSessionKeepsGuardedText(t *testing.T) {
	s := newAnswererWith(t, sessionEndpoints(), func(c *config.Config) {
		c.Guardrails = config.Guardrails{Rules: config.GuardRules{"pii": {"action": "mask"}}}
	}, "noted")
	res, _ := s.send(t, "/gw/tutor", `{"variables":{"topic":"Go","q":"Mail me at ada@example.com"}}`)
	s.send(t, "/gw/tutor", `{"variables":{"topic":"Go","q":"Thanks"}}`, SessionHeader, res.Header.Get(SessionHeader))
	if strings.Contains(s.bodies[1], "ada@example.com") || !strings.Contains(s.bodies[1], "assistant") {
		t.Errorf("history: %s", s.bodies[1])
	}
}

// logging.bodies keeps the request as the provider got it — masked —
// and the answer as sent.
func TestLoggedBodiesAreGuarded(t *testing.T) {
	s := newAnswererWith(t, sessionEndpoints(), func(c *config.Config) {
		c.Logging.Bodies = true
		c.Guardrails = config.Guardrails{Rules: config.GuardRules{"pii": {"action": "mask"}}}
	}, "fine")
	s.send(t, "/v1/chat/completions", `{"model":"m","messages":[{"role":"user","content":"I am ada@example.com"}]}`)
	ev := s.events[0].Extras()
	if len(ev.RequestBody) == 0 || strings.Contains(string(ev.RequestBody), "ada@example.com") ||
		!strings.Contains(string(ev.ResponseBody), `"fine"`) {
		t.Errorf("bodies: %s / %s", ev.RequestBody, ev.ResponseBody)
	}
	s.send(t, "/v1/chat/completions", `{"model":"m","messages":"not a list"}`)
	if b := s.events[1].Extras().RequestBody; len(b) == 0 {
		t.Error("forwarded requests keep their body even when the provider rejects them")
	}
}
