// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package oauthtest is an OAuth 2.0 authorization server for tests: it
// checks client authentication, PKCE and redirect URIs like a strict
// provider, issues short-lived tokens and can rotate refresh tokens.
package oauthtest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"
)

// Server is a running authorization server.
type Server struct {
	*httptest.Server
	ClientID, ClientSecret string
	// Basic requires HTTP Basic client authentication; otherwise the
	// credentials come in the form.
	Basic bool
	// RequirePKCE refuses authorization requests without S256.
	RequirePKCE bool
	// TTL is the access tokens' lifetime; 0 sends no expires_in.
	TTL time.Duration
	// Rotate issues a new refresh token on every refresh and voids the
	// old one.
	Rotate bool

	mu       sync.Mutex
	codes    map[string]grant // code → what it was issued for
	refresh  map[string]bool  // valid refresh tokens
	access   map[string]bool  // valid access tokens
	Counts   map[string]int   // grant_type → token requests
	Revoked  []string
	LastAuth url.Values // the last authorization request
}

type grant struct{ redirect, challenge string }

// New starts a server for one client.
func New() *Server {
	s := &Server{ClientID: "client-1", ClientSecret: "s3cret/+&", TTL: time.Hour,
		codes: map[string]grant{}, refresh: map[string]bool{}, access: map[string]bool{}, Counts: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /authorize", s.authorize)
	mux.HandleFunc("POST /token", s.token)
	mux.HandleFunc("POST /revoke", s.revoke)
	s.Server = httptest.NewServer(mux)
	return s
}

// Valid reports whether an access token is current.
func (s *Server) Valid(access string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.access[access]
}

// Expire voids every access token, as if they had run out.
func (s *Server) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.access)
}

// Count returns how many token requests of a grant type came in.
func (s *Server) Count(grantType string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Counts[grantType]
}

// authorize consents at once and redirects back with a code, as a
// person clicking "Allow" would.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	s.mu.Lock()
	s.LastAuth = q
	s.mu.Unlock()
	redirect, err := url.Parse(q.Get("redirect_uri"))
	switch {
	case q.Get("client_id") != s.ClientID || q.Get("response_type") != "code" || err != nil || redirect.Host == "":
		http.Error(w, "bad authorization request", http.StatusBadRequest)
		return
	case s.RequirePKCE && q.Get("code_challenge_method") != "S256":
		http.Error(w, "PKCE required", http.StatusBadRequest)
		return
	}
	code := token()
	s.mu.Lock()
	s.codes[code] = grant{redirect: redirect.String(), challenge: q.Get("code_challenge")}
	s.mu.Unlock()
	back := redirect.Query()
	back.Set("code", code)
	back.Set("state", q.Get("state"))
	redirect.RawQuery = back.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if !s.clientOK(r) {
		fail(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	gt := r.PostForm.Get("grant_type")
	s.Counts[gt]++
	switch gt {
	case "authorization_code":
		g, ok := s.codes[r.PostForm.Get("code")]
		delete(s.codes, r.PostForm.Get("code"))
		if !ok || g.redirect != r.PostForm.Get("redirect_uri") || !pkceOK(g.challenge, r.PostForm.Get("code_verifier")) {
			fail(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		s.issue(w, true)
	case "refresh_token":
		rt := r.PostForm.Get("refresh_token")
		if !s.refresh[rt] {
			fail(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		if s.Rotate {
			delete(s.refresh, rt)
		}
		s.issue(w, s.Rotate)
	case "client_credentials":
		s.issue(w, false)
	default:
		fail(w, http.StatusBadRequest, "unsupported_grant_type")
	}
}

// clientOK checks the client's credentials the configured way.
func (s *Server) clientOK(r *http.Request) bool {
	if s.Basic {
		id, secret, ok := r.BasicAuth()
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
		return ok && id == s.ClientID && secret == s.ClientSecret && r.PostForm.Get("client_secret") == ""
	}
	return r.PostForm.Get("client_id") == s.ClientID && r.PostForm.Get("client_secret") == s.ClientSecret
}

// issue answers with a new access token and, with withRefresh, a new
// refresh token. Called with mu held.
func (s *Server) issue(w http.ResponseWriter, withRefresh bool) {
	resp := map[string]any{"access_token": token(), "token_type": "bearer", "scope": "read"}
	s.access[resp["access_token"].(string)] = true
	if s.TTL > 0 {
		resp["expires_in"] = int(s.TTL.Seconds())
	}
	if withRefresh {
		rt := token()
		s.refresh[rt] = true
		resp["refresh_token"] = rt
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || !s.clientOK(r) {
		fail(w, http.StatusUnauthorized, "invalid_client")
		return
	}
	s.mu.Lock()
	t := r.PostForm.Get("token")
	s.Revoked = append(s.Revoked, r.PostForm.Get("token_type_hint"))
	delete(s.access, t)
	delete(s.refresh, t)
	s.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func pkceOK(challenge, verifier string) bool {
	if challenge == "" {
		return verifier == ""
	}
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]) == challenge
}

func fail(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func token() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
