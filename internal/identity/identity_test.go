// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

func resolver(t testing.TB, edit func(*config.Users)) *Resolver {
	t.Helper()
	c := config.Default()
	if edit != nil {
		edit(&c.Users)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	return New(c.Users)
}

func hdr(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Add(kv[i], kv[i+1])
	}
	return h
}

func TestFromSources(t *testing.T) {
	r := resolver(t, nil)
	both := `{"model":"m","user":"oa-user","metadata":{"user_id":"an-user"},"safety_identifier":"safe-1"}`
	cases := []struct {
		name string
		h    http.Header
		body string
		want User
	}{
		{"header wins", hdr("x-promptgate-user", "alice"), both, User{"alice", Header}},
		{"safety_identifier before user", nil, both, User{"safe-1", OpenAI}},
		{"openai user", nil, `{"user":"oa-user"}`, User{"oa-user", OpenAI}},
		{"anthropic metadata", nil, `{"metadata":{"user_id":"an-user","x":1}}`, User{"an-user", Anthropic}},
		{"invalid body value skipped", nil, `{"user":"has space","metadata":{"user_id":"an-user"}}`, User{"an-user", Anthropic}},
		{"escaped body value", nil, `{"user":"b\u006fb"}`, User{"bob", OpenAI}},
		{"nested user ignored", nil, `{"messages":[{"user":"x"}],"metadata":{"user":"y"}}`, User{}},
		{"non-string ignored", nil, `{"user":42,"metadata":"an-user"}`, User{}},
		{"not JSON", nil, `user=alice`, User{}},
		{"empty body", nil, ``, User{}},
		{"last duplicate wins", nil, `{"user":"a","user":"b"}`, User{"b", OpenAI}},
	}
	for _, c := range cases {
		got, err := r.From(c.h, []byte(c.body), config.UsersOptional)
		if err != nil || got != c.want {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
}

func TestFromOrderAndHeaderName(t *testing.T) {
	r := resolver(t, func(u *config.Users) { u.Sources = []string{"anthropic", "header"}; u.Header = "X-End-User" })
	body := []byte(`{"user":"oa","metadata":{"user_id":"an"}}`)
	if u, _ := r.From(hdr("X-End-User", "h"), body, ""); u != (User{"an", Anthropic}) {
		t.Errorf("anthropic first: %+v", u)
	}
	if u, _ := r.From(hdr("X-End-User", "h"), []byte(`{"user":"oa"}`), ""); u != (User{"h", Header}) {
		t.Errorf("openai is not a source here: %+v", u)
	}
	if u, _ := r.From(hdr("X-PromptGate-User", "x"), nil, ""); u != (User{}) {
		t.Errorf("default header name must not be read: %+v", u)
	}
	off := resolver(t, func(u *config.Users) { u.Sources = []string{} })
	if u, err := off.From(hdr("X-PromptGate-User", "x"), body, ""); off.Enabled() || u != (User{}) || err != nil {
		t.Errorf("off: %+v %v", u, err)
	}
}

func TestFromPolicies(t *testing.T) {
	r := resolver(t, func(u *config.Users) { u.MaxLength = 8 })
	h := hdr("X-PromptGate-User", "alice")
	if u, err := r.From(h, nil, config.UsersIgnore); u != (User{}) || err != nil {
		t.Errorf("ignore: %+v %v", u, err)
	}
	if u, err := r.From(h, nil, config.UsersRequired); u.ID != "alice" || err != nil {
		t.Errorf("required with id: %+v %v", u, err)
	}
	_, err := r.From(nil, []byte(`{}`), config.UsersRequired)
	if !errors.Is(err, ErrRequired) || err.Error() != "this key requires a user id: send it in the X-PromptGate-User header, "+
		"or the OpenAI user or safety_identifier field, or the Anthropic metadata.user_id field" {
		t.Errorf("required: %v", err)
	}
	for _, bad := range []http.Header{hdr("X-PromptGate-User", "has space"), hdr("X-PromptGate-User", "toolong-id"),
		hdr("X-PromptGate-User", "a", "X-PromptGate-User", "b"), hdr("X-PromptGate-User", "")} {
		_, err := r.From(bad, []byte(`{"user":"ok"}`), config.UsersOptional)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "invalid user id in X-PromptGate-User: use 1–8 characters") {
			t.Errorf("%v: %v", bad, err)
		}
	}
	// An invalid body value with a required policy is a missing id.
	if _, err := r.From(nil, []byte(`{"user":"bad id"}`), config.UsersRequired); !errors.Is(err, ErrRequired) {
		t.Errorf("invalid body + required: %v", err)
	}
}

func TestPolicy(t *testing.T) {
	r := resolver(t, func(u *config.Users) { u.Passthrough = config.UsersIgnore })
	if r.Policy(nil) != config.UsersIgnore || r.Policy(&auth.Key{}) != config.UsersOptional ||
		r.Policy(&auth.Key{Users: config.UsersRequired}) != config.UsersRequired {
		t.Error("policy resolution")
	}
}

func TestLoggedAndForwarded(t *testing.T) {
	plain := resolver(t, nil)
	u := User{ID: "alice", Source: Header}
	if plain.Logged(u) != "alice" || plain.Forwarded(u) != "" || plain.Logged(User{}) != "" {
		t.Error("plain defaults")
	}
	key := func(k string) *Resolver {
		return resolver(t, func(c *config.Users) { c.Log, c.Forward, c.HashKey = "hashed", "hashed", k })
	}
	a, b := key("0123456789abcdef"), key("fedcba9876543210")
	h := a.Logged(u)
	if len(h) != 18 || !strings.HasPrefix(h, "u_") || h != a.Forwarded(u) || h != key("0123456789abcdef").Logged(u) {
		t.Errorf("hash %q must be stable and shared by log and forward", h)
	}
	if h == b.Logged(u) || h == a.Logged(User{ID: "alicf"}) || a.Forwarded(User{}) != "" {
		t.Error("hash must depend on key and id")
	}
	fwd := resolver(t, func(c *config.Users) { c.Forward = "plain" })
	if fwd.Forwarded(u) != "alice" || fwd.Logged(u) != "alice" {
		t.Error("plain forward")
	}
	if None.String() != "" || Anthropic.String() != "anthropic" {
		t.Error("source names")
	}
}

func FuzzFrom(f *testing.F) {
	for _, s := range []string{`{"user":"a"}`, `{"metadata":{"user_id":"b"}}`, `{"safety_identifier":"c\u0041"}`, `{`, `[]`} {
		f.Add([]byte(s), "hdr")
	}
	r := resolver(f, nil)
	f.Fuzz(func(t *testing.T, body []byte, header string) {
		u, err := r.From(hdr("X-PromptGate-User", header), body, config.UsersOptional)
		if err == nil && u.ID != "" && !config.ValidUserID(u.ID, 128) {
			t.Fatalf("returned invalid id %q", u.ID)
		}
		if err != nil && !errors.Is(err, ErrInvalid) {
			t.Fatalf("unexpected error %v", err)
		}
	})
}

func BenchmarkFrom(b *testing.B) {
	r := resolver(b, nil)
	body := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"` + strings.Repeat("hello ", 300) +
		`"}],"user":"customer-4711"}`)
	h := hdr("Content-Type", "application/json")
	b.Run("header", func(b *testing.B) {
		hh := hdr("X-PromptGate-User", "customer-4711")
		var none [3]jsonsniff.Field // as the proxy passes them: sniffed already
		for b.Loop() {
			_, _ = r.FromFields(hh, body, &none, config.UsersOptional)
		}
	})
	b.Run("body-2KB", func(b *testing.B) {
		for b.Loop() {
			_, _ = r.From(h, body, config.UsersOptional)
		}
	})
}
