// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// API Gateway defaults.
const (
	DefaultAPIMount         = "/api"
	DefaultAPITimeout       = Duration(30 * time.Second)
	DefaultAPIRequestBytes  = 10 << 20
	DefaultAPIResponseBytes = 100 << 20
	maxAPIRetries           = 5
)

// API is one HTTP API behind the API Gateway, served on
// <mount>/<name>/<path>: the path below the name is joined to URL.
type API struct {
	// URL is the base every request goes to, e.g. https://api.github.com;
	// with an OAuth connection of a preset it defaults to the preset's API.
	URL string `yaml:"url" json:"url"`
	// OAuth names the connection (oauth.connections) whose access token
	// goes upstream as Authorization.
	OAuth string `yaml:"oauth,omitempty" json:"oauth,omitempty"`
	// Methods allowed; empty allows GET, HEAD, POST, PUT, PATCH, DELETE
	// and OPTIONS.
	Methods []string   `yaml:"methods,omitempty" json:"methods,omitempty"`
	Headers APIHeaders `yaml:"headers,omitempty" json:"headers,omitzero"`
	// Timeout bounds one call up to the end of the response; default 30s.
	Timeout Duration `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	// MaxRequestBytes caps the body sent upstream; default 10 MiB.
	MaxRequestBytes int64 `yaml:"max_request_bytes,omitempty" json:"max_request_bytes,omitempty"`
	// MaxResponseBytes caps the body passed back; default 100 MiB.
	MaxResponseBytes int64 `yaml:"max_response_bytes,omitempty" json:"max_response_bytes,omitempty"`
	// Query is keep (default) or drop: whether the caller's query string
	// reaches the API.
	Query string `yaml:"query,omitempty" json:"query,omitempty"`
	// Retries repeats GET, HEAD, OPTIONS, PUT and DELETE after a
	// connection error or a 502, 503 or 504; default 0.
	Retries int `yaml:"retries,omitempty" json:"retries,omitempty"`
	// Private allows the API to live on a private, loopback or
	// link-local address. Off, such destinations are refused (SSRF).
	Private bool `yaml:"private,omitempty" json:"private,omitempty"`
	// Forwarded adds X-Forwarded-For and X-Forwarded-Proto.
	Forwarded bool `yaml:"forwarded,omitempty" json:"forwarded,omitempty"`
	// Disabled keeps the entry but answers 404.
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
	// Classify overrides what a call does (read, write, delete) for keys'
	// access levels: a search sent as POST reads.
	Classify []APIRule `yaml:"classify,omitempty" json:"classify,omitempty"`
}

// APIHeaders shapes the request headers sent upstream. Hop-by-hop
// headers, Host, the caller's credentials (Authorization, X-Api-Key,
// Api-Key, Cookie), Proxy-*, X-Forwarded-* and X-PromptGate-* headers
// are never forwarded.
type APIHeaders struct {
	// Forward is an allowlist of caller headers; empty forwards all but
	// the blocked ones.
	Forward []string `yaml:"forward,omitempty" json:"forward,omitempty"`
	// Block drops these caller headers.
	Block []string `yaml:"block,omitempty" json:"block,omitempty"`
	// Set adds or overrides headers. Values may use ${ENV} and the
	// placeholders {{ key }}, {{ user }} and {{ request_id }}. Never
	// logged or shown.
	Set map[string]string `yaml:"set,omitempty" json:"-"`
}

// API query modes.
const (
	APIQueryKeep = "keep"
	APIQueryDrop = "drop"
)

// APIMethods are the methods an API may allow.
var APIMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

// APIPlaceholders are the {{ … }} names header values may use.
var APIPlaceholders = []string{"key", "user", "request_id"}

// apiNeverForwarded are caller headers no setting forwards.
var apiNeverForwarded = []string{"authorization", "x-api-key", "api-key", "cookie", "host", "proxy-authorization", "proxy-connection"}

// apiNotSettable are headers the gateway itself controls.
var apiNotSettable = []string{"host", "content-length", "transfer-encoding", "connection", "te", "trailer",
	"upgrade", "keep-alive", "proxy-connection"}

var apiPlaceholder = regexp.MustCompile(`\{\{\s*([A-Za-z_]*)\s*\}\}`)

// APIsOn reports whether any API is configured.
func (c *Config) APIsOn() bool { return len(c.APIs) > 0 }

func (c *Config) applyAPIDefaults() {
	for name, a := range c.APIs {
		if a.URL == "" && a.OAuth != "" {
			a.URL = c.OAuth.Connections[a.OAuth].APIURL()
		}
		if a.Timeout == 0 {
			a.Timeout = DefaultAPITimeout
		}
		if a.MaxRequestBytes == 0 {
			a.MaxRequestBytes = DefaultAPIRequestBytes
		}
		if a.MaxResponseBytes == 0 {
			a.MaxResponseBytes = DefaultAPIResponseBytes
		}
		if a.Query == "" {
			a.Query = APIQueryKeep
		}
		for i, m := range a.Methods {
			a.Methods[i] = strings.ToUpper(m)
		}
		c.APIs[name] = a
	}
}

func (c *Config) validateAPIs() []error {
	var errs []error
	for _, name := range sortedKeys(c.APIs) {
		where := "apis." + name
		if !mcpServerName.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s: name must be lowercase letters, digits or '-' (max 32)", where))
		}
		a := c.APIs[name]
		for _, err := range a.validate() {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
		if err := c.checkOAuthRef(a.OAuth, a.Headers.Set, false); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
	}
	for _, ref := range sortedKeys(c.Guardrails.APIs) {
		if _, ok := c.APIs[ref]; !ok {
			errs = append(errs, fmt.Errorf("guardrails.apis.%s: unknown API %q", ref, ref))
		}
	}
	for _, ref := range sortedKeys(c.Limits.APIs) {
		if _, ok := c.APIs[ref]; !ok && ref != AnyLimit {
			errs = append(errs, fmt.Errorf("limits.apis.%s: unknown API %q", ref, ref))
		}
	}
	for i, k := range c.Keys {
		for _, ref := range k.APIs {
			if _, ok := c.APIs[ref]; !ok {
				errs = append(errs, fmt.Errorf("keys[%d] (%s): apis: unknown API %q", i, k.Name, ref))
			}
		}
		for _, ref := range sortedKeys(k.Access) {
			if name, ok := strings.CutPrefix(ref, "api:"); ok && checkAccessRef(ref) == nil {
				if _, ok := c.APIs[name]; !ok {
					errs = append(errs, fmt.Errorf("keys[%d] (%s): access: unknown API %q", i, k.Name, name))
				}
			}
		}
	}
	return errs
}

func (a API) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	u, err := url.Parse(a.URL)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		add("url %q must be an absolute http(s) URL", a.URL)
	case u.User != nil:
		add("url: credentials in the URL are not allowed — use headers.set with ${ENV}")
	case u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(a.URL, "?"):
		add("url: no query or fragment — the caller's query is appended (query: keep)")
	}
	if err := validateAPIRules(a.Classify); err != nil {
		add("%v", err)
	}
	for _, m := range a.Methods {
		if !slices.Contains(APIMethods, m) {
			add("methods: %q is not one of %s", m, strings.Join(APIMethods, ", "))
		}
	}
	for _, h := range append(slices.Clone(a.Headers.Forward), a.Headers.Block...) {
		if !headerToken.MatchString(h) {
			add("headers: %q is not a header name", h)
		}
	}
	for _, h := range a.Headers.Forward {
		if slices.Contains(apiNeverForwarded, strings.ToLower(h)) {
			add("headers.forward: %s is never forwarded — use headers.set or an OAuth connection", h)
		}
	}
	for _, h := range sortedKeys(a.Headers.Set) {
		v := a.Headers.Set[h]
		switch {
		case !headerToken.MatchString(h):
			add("headers.set: %q is not a header name", h)
		case slices.Contains(apiNotSettable, strings.ToLower(h)):
			add("headers.set: %s is set by the gateway itself", h)
		case strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }):
			add("headers.set.%s: the value contains control characters (CR, LF, …)", h)
		}
		for _, m := range apiPlaceholder.FindAllStringSubmatch(v, -1) {
			if !slices.Contains(APIPlaceholders, m[1]) {
				add("headers.set.%s: {{ %s }} is not one of {{ key }}, {{ user }}, {{ request_id }}", h, m[1])
			}
		}
		if rest := apiPlaceholder.ReplaceAllString(v, ""); strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
			add("headers.set.%s: unbalanced {{ }}", h)
		}
	}
	if a.Timeout < 0 || a.MaxRequestBytes < 0 || a.MaxResponseBytes < 0 {
		add("timeout, max_request_bytes, max_response_bytes: must not be negative")
	}
	if a.Query != APIQueryKeep && a.Query != APIQueryDrop {
		add("query: %q is not one of keep, drop", a.Query)
	}
	if a.Retries < 0 || a.Retries > maxAPIRetries {
		add("retries: must be 0–%d", maxAPIRetries)
	}
	return errs
}

// APIHeaderValue fills a header value's placeholders.
func APIHeaderValue(v string, vars func(name string) string) string {
	if !strings.Contains(v, "{{") {
		return v
	}
	return apiPlaceholder.ReplaceAllStringFunc(v, func(m string) string {
		return vars(apiPlaceholder.FindStringSubmatch(m)[1])
	})
}

// APINeverForwarded reports whether a caller header is never passed on,
// whatever headers.forward says.
func APINeverForwarded(lower string) bool { return slices.Contains(apiNeverForwarded, lower) }
