// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/oauth/presets"
)

// OAuth configures the OAuth connections PromptGate holds tokens for:
// the API Gateway and MCP servers send them upstream, callers never see
// them.
type OAuth struct {
	// RedirectURL is where providers send the browser back after
	// consent; register it with every OAuth app. Default: /oauth/callback
	// on the web UI.
	RedirectURL string                     `yaml:"redirect_url"`
	Connections map[string]OAuthConnection `yaml:"connections"`
}

// OAuthConnection is one OAuth client at one provider. A preset fills
// in the endpoints; fields set here override it.
type OAuthConnection struct {
	Preset string `yaml:"preset,omitempty" json:"preset,omitempty"`
	// Grant is authorization_code (default: a person consents once) or
	// client_credentials (machine to machine, no consent).
	Grant        string `yaml:"grant,omitempty" json:"grant,omitempty"`
	ClientID     string `yaml:"client_id" json:"client_id"`
	ClientSecret string `yaml:"client_secret,omitempty" json:"-"`
	// Scopes requested; default: the preset's.
	Scopes []string `yaml:"scopes,omitempty" json:"scopes,omitempty"`
	// Config fills the preset's per-tenant fields, e.g. {subdomain: acme}.
	Config       map[string]string `yaml:"config,omitempty" json:"config,omitempty"`
	AuthorizeURL string            `yaml:"authorize_url,omitempty" json:"authorize_url,omitempty"`
	TokenURL     string            `yaml:"token_url,omitempty" json:"token_url,omitempty"`
	RefreshURL   string            `yaml:"refresh_url,omitempty" json:"refresh_url,omitempty"`
	RevokeURL    string            `yaml:"revoke_url,omitempty" json:"revoke_url,omitempty"`
	// TokenAuth is how the client authenticates at the token endpoint:
	// post (default) or basic.
	TokenAuth string `yaml:"token_auth,omitempty" json:"token_auth,omitempty"`
	// PKCE sends an S256 code challenge; default: the preset's (on).
	PKCE *bool `yaml:"pkce,omitempty" json:"pkce,omitempty"`
	// Params are extra parameters of the authorization request (and of
	// a client_credentials token request), e.g. {audience: …}.
	Params map[string]string `yaml:"params,omitempty" json:"params,omitempty"`
	// Resource names the API the token is for (RFC 8707), sent with the
	// authorization and every token request; MCP servers require it.
	Resource string `yaml:"resource,omitempty" json:"resource,omitempty"`
	Disabled bool   `yaml:"disabled,omitempty" json:"disabled,omitempty"`
}

// OAuthAuto is the oauth value of an MCP server that finds its
// authorization server itself (MCP authorization: RFC 9728 metadata,
// dynamic client registration). Its connection is named MCPConnection.
const OAuthAuto = "auto"

// MCPConnection names the discovered connection of an MCP server.
func MCPConnection(server string) string { return "mcp:" + server }

// OAuth grants.
const (
	GrantAuthorizationCode = "authorization_code"
	GrantClientCredentials = "client_credentials"
)

// oauthReserved are parameters PromptGate sets itself.
var oauthReserved = []string{"response_type", "client_id", "client_secret", "redirect_uri", "state", "scope",
	"code_challenge", "code_challenge_method", "grant_type", "code", "code_verifier", "refresh_token", "resource"}

// Resolve returns the connection with its preset applied: every
// endpoint filled in, scopes, client authentication and PKCE settled.
func (c OAuthConnection) Resolve() OAuthConnection {
	r := c
	p, ok := presets.Get(c.Preset)
	if !ok {
		p = presets.Preset{ScopeSeparator: " ", TokenAuth: presets.AuthPost, PKCE: true}
	}
	p = p.Resolve(c.Config)
	pick := func(own, preset string) string {
		if own != "" {
			return own
		}
		return preset
	}
	r.AuthorizeURL, r.TokenURL = pick(c.AuthorizeURL, p.AuthorizeURL), pick(c.TokenURL, p.TokenURL)
	r.RefreshURL, r.RevokeURL = pick(c.RefreshURL, p.RefreshURL), pick(c.RevokeURL, p.RevokeURL)
	r.RefreshURL = pick(r.RefreshURL, r.TokenURL)
	r.TokenAuth = pick(c.TokenAuth, p.TokenAuth)
	r.Grant = pick(c.Grant, GrantAuthorizationCode)
	if c.Scopes == nil {
		r.Scopes = p.Scopes
	}
	if c.PKCE == nil {
		r.PKCE = &p.PKCE
	}
	if len(p.Params) > 0 {
		params := map[string]string{}
		for k, v := range p.Params {
			params[k] = v
		}
		for k, v := range c.Params {
			params[k] = v
		}
		r.Params = params
	}
	return r
}

// ScopeString joins the resolved scopes the way the provider expects.
func (c OAuthConnection) ScopeString() string {
	if p, ok := presets.Get(c.Preset); ok {
		return p.Scope(c.Scopes)
	}
	return strings.Join(c.Scopes, " ")
}

func (c *Config) validateOAuth() []error {
	var errs []error
	if u := c.OAuth.RedirectURL; u != "" {
		if err := oauthURL(u); err != nil {
			errs = append(errs, fmt.Errorf("oauth.redirect_url: %w", err))
		}
	}
	for _, name := range sortedKeys(c.OAuth.Connections) {
		where := "oauth.connections." + name
		if !mcpServerName.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s: name must be lowercase letters, digits or '-' (max 32)", where))
		}
		for _, err := range c.OAuth.Connections[name].validate() {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
	}
	return errs
}

func (c OAuthConnection) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.Preset != "" {
		p, ok := presets.Get(c.Preset)
		if !ok {
			add("preset %q is unknown (list them with: promptgate oauth presets)", c.Preset)
			return errs
		}
		if err := p.Check(c.Config); err != nil {
			add("%w", err)
			return errs
		}
	} else if len(c.Config) > 0 {
		add("config fills a preset's fields; without a preset set the URLs themselves")
	}
	r := c.Resolve()
	switch r.Grant {
	case GrantAuthorizationCode:
		if r.AuthorizeURL == "" {
			add("authorize_url is required without a preset")
		}
	case GrantClientCredentials:
		if c.ClientSecret == "" {
			add("client_credentials needs client_secret")
		}
	default:
		add("grant: %q is not one of authorization_code, client_credentials", c.Grant)
	}
	if c.ClientID == "" {
		add("client_id is required")
	}
	if r.TokenURL == "" {
		add("token_url is required without a preset")
	}
	for what, u := range map[string]string{"authorize_url": r.AuthorizeURL, "token_url": r.TokenURL,
		"refresh_url": r.RefreshURL, "revoke_url": r.RevokeURL} {
		if u != "" {
			if err := oauthURL(u); err != nil {
				add("%s: %w", what, err)
			}
		}
	}
	if r.TokenAuth != presets.AuthPost && r.TokenAuth != presets.AuthBasic {
		add("token_auth: %q is not one of post, basic", c.TokenAuth)
	}
	for _, k := range sortedKeys(c.Params) {
		if slices.Contains(oauthReserved, k) {
			add("params.%s is set by PromptGate", k)
		}
	}
	for _, s := range c.Scopes {
		if s == "" || strings.ContainsAny(s, " \t\r\n") {
			add("scopes: %q is not one scope", s)
		}
	}
	if c.Resource != "" {
		if u, err := url.Parse(c.Resource); err != nil || !u.IsAbs() || u.Fragment != "" {
			add("resource: %q must be an absolute URI without fragment", c.Resource)
		}
	}
	return errs
}

// oauthURL accepts https, and http only on this machine (a local test
// provider): tokens never travel in the clear.
func oauthURL(s string) error {
	u, err := url.Parse(s)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return fmt.Errorf("%q must be an absolute https URL", s)
	case u.User != nil || u.Fragment != "":
		return fmt.Errorf("%q: no credentials or fragment", s)
	case u.Scheme == "http" && !loopbackHost(u.Hostname()):
		return fmt.Errorf("%q: tokens travel only over https (http only for localhost)", s)
	}
	return nil
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// OAuthCallbackPath is where the web UI receives authorizations.
const OAuthCallbackPath = "/oauth/callback"

// OAuthRedirect is the redirect_uri sent to providers: oauth.redirect_url,
// or the web UI's callback — on the gateway's port with ui.mount, else
// on ui.listen. An unspecified host (0.0.0.0) becomes 127.0.0.1; set
// redirect_url when the browser reaches PromptGate under another name.
func (c *Config) OAuthRedirect() string {
	if c.OAuth.RedirectURL != "" {
		return c.OAuth.RedirectURL
	}
	if c.UI.Mount != "" {
		return "http://" + localAddr(c.Server.Listen) + c.UI.Mount + OAuthCallbackPath
	}
	return "http://" + localAddr(c.UI.Listen) + OAuthCallbackPath
}

func localAddr(hostport string) string {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return hostport
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// APIURL is the API base of the connection's preset, tenant fields
// filled in; "" without a preset.
func (c OAuthConnection) APIURL() string {
	p, ok := presets.Get(c.Preset)
	if !ok || p.Check(c.Config) != nil {
		return ""
	}
	return p.Resolve(c.Config).APIURL
}

// checkOAuthRef checks an oauth: reference of an API or MCP server: the
// connection exists, and no static Authorization header competes.
func (c *Config) checkOAuthRef(ref string, headers map[string]string, auto bool) error {
	switch {
	case ref == "":
		return nil
	case ref == OAuthAuto && !auto:
		return fmt.Errorf("oauth: auto is for MCP servers; name a connection of oauth.connections")
	case ref == OAuthAuto:
	default:
		if _, ok := c.OAuth.Connections[ref]; !ok {
			return fmt.Errorf("oauth: unknown connection %q (oauth.connections)", ref)
		}
	}
	for h := range headers {
		if strings.EqualFold(h, "Authorization") {
			return fmt.Errorf("oauth and an Authorization header exclude each other")
		}
	}
	return nil
}
