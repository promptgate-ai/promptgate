// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// discovered is what MCP authorization discovery found for one server,
// plus the client it registered there. It is stored sealed with the
// connection's tokens.
type discovered struct {
	ServerURL    string   `json:"server_url"`
	Resource     string   `json:"resource"`
	Issuer       string   `json:"issuer,omitempty"`
	AuthorizeURL string   `json:"authorize_url"`
	TokenURL     string   `json:"token_url"`
	RevokeURL    string   `json:"revoke_url,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret,omitempty"`
	TokenAuth    string   `json:"token_auth"`
	Redirect     string   `json:"redirect"` // the redirect URI the client was registered with
}

// resourceMetadata is RFC 9728's protected resource metadata.
type resourceMetadata struct {
	Resource             string   `json:"resource"`
	AuthorizationServers []string `json:"authorization_servers"`
	ScopesSupported      []string `json:"scopes_supported"`
}

// serverMetadata is RFC 8414's (and OpenID Connect's) metadata.
type serverMetadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RegistrationEndpoint  string   `json:"registration_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	ChallengeMethods      []string `json:"code_challenge_methods_supported"`
	TokenAuthMethods      []string `json:"token_endpoint_auth_methods_supported"`
}

// discover follows the MCP authorization spec from a server's URL to a
// registered client: the 401's WWW-Authenticate (or the well-known
// URIs) names the resource metadata, that names the authorization
// server, whose metadata gives the endpoints; then the client registers
// dynamically (RFC 7591) for the redirect URI.
func (m *Manager) discover(ctx context.Context, serverURL, redirect string) (discovered, error) {
	d := discovered{ServerURL: serverURL, Resource: canonical(serverURL), Redirect: redirect}
	prmURL, scope := m.challenge(ctx, serverURL)
	var prm resourceMetadata
	found := false
	for _, u := range append(nonEmpty(prmURL), wellKnown(serverURL, "oauth-protected-resource")...) {
		if m.getJSON(ctx, u, &prm) == nil && len(prm.AuthorizationServers) > 0 {
			found = true
			break
		}
	}
	issuer := origin(serverURL) // 2025-03-26: the server's origin is the authorization server
	if found {
		issuer = prm.AuthorizationServers[0]
		if prm.Resource != "" {
			d.Resource = prm.Resource
		}
	}
	d.Scopes = strings.Fields(scope)
	if len(d.Scopes) == 0 {
		d.Scopes = prm.ScopesSupported
	}
	var md serverMetadata
	ok := false
	for _, u := range append(wellKnown(issuer, "oauth-authorization-server"), oidcWellKnown(issuer)...) {
		if m.getJSON(ctx, u, &md) == nil && md.AuthorizationEndpoint != "" && md.TokenEndpoint != "" {
			ok = true
			break
		}
	}
	switch {
	case ok && !slices.Contains(md.ChallengeMethods, "S256"):
		return d, fmt.Errorf("the authorization server %s doesn't announce PKCE S256, which MCP requires", issuer)
	case ok:
		d.Issuer, d.AuthorizeURL, d.TokenURL, d.RevokeURL = md.Issuer, md.AuthorizationEndpoint, md.TokenEndpoint, md.RevocationEndpoint
	case found:
		return d, fmt.Errorf("no authorization server metadata at %s", issuer)
	default: // 2025-03-26 defaults when the server publishes no metadata
		d.AuthorizeURL, d.TokenURL, md.RegistrationEndpoint = issuer+"/authorize", issuer+"/token", issuer+"/register"
	}
	if md.RegistrationEndpoint == "" {
		return d, fmt.Errorf("%s offers no dynamic client registration — register an OAuth app there and use a named connection (oauth.connections) with resource: %s", issuer, d.Resource)
	}
	return d, m.register(ctx, &d, md.RegistrationEndpoint, md.TokenAuthMethods)
}

// challenge asks the server without a token and reads the 401's
// WWW-Authenticate: Bearer resource_metadata="…", scope="…".
func (m *Manager) challenge(ctx context.Context, serverURL string) (prm, scope string) {
	body := `{"jsonrpc":"2.0","id":0,"method":"ping"}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL, strings.NewReader(body))
	if err != nil {
		return "", ""
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := m.client().Do(req)
	if err != nil {
		return "", ""
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		return "", ""
	}
	for _, h := range resp.Header.Values("WWW-Authenticate") {
		params := authParams(h)
		if prm == "" {
			prm = params["resource_metadata"]
		}
		if scope == "" {
			scope = params["scope"]
		}
	}
	return prm, scope
}

// register registers PromptGate as a client (RFC 7591): a public client
// with PKCE unless the server hands out a secret.
func (m *Manager) register(ctx context.Context, d *discovered, endpoint string, methods []string) error {
	req := map[string]any{"client_name": "PromptGate", "redirect_uris": []string{d.Redirect},
		"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
		"token_endpoint_auth_method": "none"}
	if len(d.Scopes) > 0 {
		req["scope"] = strings.Join(d.Scopes, " ")
	}
	if len(methods) > 0 && !slices.Contains(methods, "none") {
		req["token_endpoint_auth_method"] = "client_secret_post"
	}
	b, _ := json.Marshal(req)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return err
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "application/json")
	resp, err := m.client().Do(hr)
	if err != nil {
		return fmt.Errorf("client registration: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		AuthMethod   string `json:"token_endpoint_auth_method"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || resp.StatusCode >= 300 || out.ClientID == "" {
		return fmt.Errorf("client registration at %s answered %d %s %s", endpoint, resp.StatusCode, out.Error, out.Description)
	}
	d.ClientID, d.ClientSecret, d.TokenAuth = out.ClientID, out.ClientSecret, "post"
	if out.AuthMethod == "client_secret_basic" {
		d.TokenAuth = "basic"
	}
	return nil
}

// getJSON fetches a metadata document.
func (m *Manager) getJSON(ctx context.Context, u string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := m.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(v)
}

// wellKnown are the RFC 8615 locations of a document for a URL with a
// path: inserted before the path first, then at the root.
func wellKnown(raw, name string) []string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil
	}
	base := u.Scheme + "://" + u.Host + "/.well-known/" + name
	if p := strings.TrimSuffix(u.EscapedPath(), "/"); p != "" {
		return []string{base + p, base}
	}
	return []string{base}
}

// oidcWellKnown are OpenID Connect discovery's locations for an issuer.
func oidcWellKnown(issuer string) []string {
	out := wellKnown(issuer, "openid-configuration")
	if u, err := url.Parse(issuer); err == nil && strings.Trim(u.Path, "/") != "" {
		out = append(out, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration")
	}
	return out
}

// canonical is a server URL as a resource indicator: no fragment, no
// trailing slash on a bare host.
func canonical(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Fragment = ""
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if u.Path == "/" {
		u.Path = ""
	}
	return u.String()
}

func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Scheme + "://" + u.Host
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// authParams reads the auth-params of a WWW-Authenticate challenge:
// name=value or name="quoted value", comma-separated.
func authParams(h string) map[string]string {
	out := map[string]string{}
	if i := strings.IndexByte(h, ' '); i >= 0 {
		h = h[i+1:]
	}
	for h != "" {
		h = strings.TrimLeft(h, " ,")
		eq := strings.IndexByte(h, '=')
		if eq < 0 {
			break
		}
		name := strings.ToLower(strings.TrimSpace(h[:eq]))
		h = h[eq+1:]
		var val string
		if strings.HasPrefix(h, `"`) {
			end := 1
			var b strings.Builder
			for end < len(h) && h[end] != '"' {
				if h[end] == '\\' && end+1 < len(h) {
					end++
				}
				b.WriteByte(h[end])
				end++
			}
			val, h = b.String(), h[min(end+1, len(h)):]
		} else {
			end := strings.IndexByte(h, ',')
			if end < 0 {
				end = len(h)
			}
			val, h = strings.TrimSpace(h[:end]), h[end:]
		}
		out[name] = val
	}
	return out
}
