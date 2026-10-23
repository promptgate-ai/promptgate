// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package auth

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestGenerateAndLookup(t *testing.T) {
	plain, hash, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, KeyPrefix) || len(plain) != len(KeyPrefix)+43 || hash != Hash(plain) {
		t.Fatalf("plain=%q hash=%q", plain, hash)
	}
	other, _, _ := Generate()
	if other == plain {
		t.Fatal("keys must be random")
	}
	store, err := NewKeyStore([]config.Key{
		{Name: "ci", Hash: hash, Providers: []string{"openai"}, Users: config.UsersRequired},
		{Name: "old", Hash: Hash("pg_old"), Disabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if store.Len() != 1 {
		t.Errorf("disabled keys must be skipped, len=%d", store.Len())
	}
	k, ok := store.Lookup(plain)
	if !ok || k.Name != "ci" || !k.Allows("openai") || k.Allows("anthropic") || k.Users != config.UsersRequired {
		t.Fatalf("lookup = %+v %v", k, ok)
	}
	if _, ok := store.Lookup("pg_old"); ok {
		t.Error("disabled key must not verify")
	}
	if !(&Key{}).Allows("anything") {
		t.Error("unrestricted key must allow every provider")
	}
}

func TestNewKeyStoreRejectsBadHashes(t *testing.T) {
	for _, h := range []string{"md5:x", "sha256:zz", "sha256:abcd"} {
		if _, err := NewKeyStore([]config.Key{{Name: "x", Hash: h}}); err == nil {
			t.Errorf("hash %q must be rejected", h)
		}
	}
}

func TestCredential(t *testing.T) {
	cases := []struct {
		h    http.Header
		want string
	}{
		{http.Header{"Authorization": {"Bearer sk-1"}}, "sk-1"},
		{http.Header{"Authorization": {"bearer  sk-2 "}}, "sk-2"},
		{http.Header{"Authorization": {"Basic abc"}}, ""},
		{http.Header{"X-Api-Key": {"sk-ant-3"}}, "sk-ant-3"},
		{http.Header{"Api-Key": {"az-4"}}, "az-4"},
		{http.Header{}, ""},
	}
	for _, c := range cases {
		if got := Credential(c.h); got != c.want {
			t.Errorf("Credential(%v) = %q, want %q", c.h, got, c.want)
		}
	}
}

func TestDecide(t *testing.T) {
	plain, hash, _ := Generate()
	store, _ := NewKeyStore([]config.Key{{Name: "k", Hash: hash}})
	cases := []struct {
		mode    config.AuthMode
		cred    string
		managed bool
		pass    string
		err     error
	}{
		{config.AuthAuto, "", false, "", ErrMissingKey},
		{config.AuthAuto, plain, true, "", nil},
		{config.AuthAuto, "pg_wrong", false, "", ErrInvalidKey},
		{config.AuthAuto, "sk-x", false, "sk-x", nil},
		{config.AuthPassthrough, "sk-x", false, "sk-x", nil},
		{config.AuthPassthrough, plain, false, "", ErrManagedOff},
		{config.AuthKeys, plain, true, "", nil},
		{config.AuthKeys, "sk-x", false, "", ErrPassthroughOff},
		{config.AuthKeys, "", false, "", ErrMissingKey},
	}
	for _, c := range cases {
		d, err := Decide(c.mode, c.cred, store)
		if !errors.Is(err, c.err) || (d.Managed != nil) != c.managed || d.PassKey != c.pass {
			t.Errorf("Decide(%s, %q) = %+v, %v", c.mode, c.cred, d, err)
		}
	}
}

func BenchmarkLookup(b *testing.B) {
	plain, hash, _ := Generate()
	store, _ := NewKeyStore([]config.Key{{Name: "k", Hash: hash}})
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := store.Lookup(plain); !ok {
			b.Fatal("lookup failed")
		}
	}
}

func TestKeyMCP(t *testing.T) {
	all := &Key{}
	if !all.AllowsMCPServer("x") || !all.AllowsMCPTool("x", "t") || !all.UsesMCPServer("x") {
		t.Error("an empty list allows everything")
	}
	k := &Key{MCP: []string{"github", "files/read_file"}}
	for _, c := range []struct {
		server, tool       string
		whole, tool_, uses bool
	}{
		{"github", "create_issue", true, true, true},
		{"files", "read_file", false, true, true},
		{"files", "write_file", false, false, true},
		{"fil", "es/read_file", false, false, false},
		{"linear", "get_issue", false, false, false},
	} {
		if k.AllowsMCPServer(c.server) != c.whole || k.AllowsMCPTool(c.server, c.tool) != c.tool_ || k.UsesMCPServer(c.server) != c.uses {
			t.Errorf("%s/%s: whole %v tool %v uses %v", c.server, c.tool,
				k.AllowsMCPServer(c.server), k.AllowsMCPTool(c.server, c.tool), k.UsesMCPServer(c.server))
		}
	}
}

func TestKeyAPIs(t *testing.T) {
	if !(&Key{}).AllowsAPI("github") {
		t.Error("an empty list allows every API")
	}
	k := &Key{APIs: []string{"github"}}
	if !k.AllowsAPI("github") || k.AllowsAPI("jira") {
		t.Error("APIs allowlist")
	}
	s, err := NewKeyStore([]config.Key{{Name: "ci", Hash: Hash("pg_x"), APIs: []string{"github"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Lookup("pg_x"); got == nil || got.AllowsAPI("jira") {
		t.Errorf("store key = %+v", got)
	}
}
