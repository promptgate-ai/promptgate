// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package presets is the catalogue of OAuth providers PromptGate knows:
// their endpoints, scopes and quirks (PKCE, how the client
// authenticates, extra parameters), embedded in the binary.
package presets

import (
	_ "embed"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

//go:embed presets.yaml
var raw []byte

// Token endpoint client authentication (RFC 6749 §2.3.1).
const (
	AuthPost  = "post"  // client_id and client_secret in the form body
	AuthBasic = "basic" // HTTP Basic with the client credentials
)

// Preset is one provider.
type Preset struct {
	Name     string `yaml:"-"`
	Title    string `yaml:"title"`
	Category string `yaml:"category"`
	// URLs; {field} placeholders are filled from a connection's config.
	AuthorizeURL string   `yaml:"authorize_url"`
	TokenURL     string   `yaml:"token_url"`
	RefreshURL   string   `yaml:"refresh_url"` // when refreshes go elsewhere (Figma)
	RevokeURL    string   `yaml:"revoke_url"`  // RFC 7009; empty: disconnect only forgets
	APIURL       string   `yaml:"api_url"`     // the API's base, a hint for apis.<name>.url
	Docs         string   `yaml:"docs"`
	Scopes       []string `yaml:"-"`
	// ScopeSeparator joins scopes; " " unless the provider wants ",".
	ScopeSeparator string `yaml:"scope_separator"`
	// PKCE sends an S256 code challenge; on unless the provider rejects it.
	PKCE      bool              `yaml:"-"`
	TokenAuth string            `yaml:"token_auth"`
	Params    map[string]string `yaml:"params"` // added to the authorization request
	Fields    map[string]Field  `yaml:"fields"`
}

// Field is a per-tenant value a preset's URLs need.
type Field struct {
	Pattern string `yaml:"pattern"`
	Hint    string `yaml:"hint"`
	re      *regexp.Regexp
}

// entry is a preset as written, with pkce optional.
type entry struct {
	Preset `yaml:",inline"`
	Scopes []string `yaml:"scopes"`
	PKCE   *bool    `yaml:"pkce"`
}

var catalogue = func() map[string]Preset {
	var m map[string]entry
	if err := yaml.Unmarshal(raw, &m); err != nil {
		panic(fmt.Sprintf("presets.yaml: %v", err))
	}
	out := make(map[string]Preset, len(m))
	for name, e := range m {
		p := e.Preset
		p.Name, p.Scopes, p.PKCE = name, e.Scopes, e.PKCE == nil || *e.PKCE
		if p.ScopeSeparator == "" {
			p.ScopeSeparator = " "
		}
		if p.TokenAuth == "" {
			p.TokenAuth = AuthPost
		}
		for f, fd := range p.Fields {
			fd.re = regexp.MustCompile(fd.Pattern)
			p.Fields[f] = fd
		}
		out[name] = p
	}
	return out
}()

// Get returns a preset by name.
func Get(name string) (Preset, bool) {
	p, ok := catalogue[name]
	return p, ok
}

// Names lists every preset, sorted.
func Names() []string { return slices.Sorted(maps.Keys(catalogue)) }

// All returns every preset, sorted by name.
func All() []Preset {
	out := make([]Preset, 0, len(catalogue))
	for _, n := range Names() {
		out = append(out, catalogue[n])
	}
	return out
}

var placeholder = regexp.MustCompile(`\{([a-z_]+)\}`)

// Check reports a missing or malformed tenant field, or a value for a
// field the preset doesn't have.
func (p Preset) Check(config map[string]string) error {
	for _, f := range slices.Sorted(maps.Keys(p.Fields)) {
		v, ok := config[f]
		switch {
		case !ok || v == "":
			return fmt.Errorf("config.%s is required (%s)", f, p.Fields[f].Hint)
		case !p.Fields[f].re.MatchString(v):
			return fmt.Errorf("config.%s: %q doesn't match %s (%s)", f, v, p.Fields[f].Pattern, p.Fields[f].Hint)
		}
	}
	for _, f := range slices.Sorted(maps.Keys(config)) {
		if _, ok := p.Fields[f]; !ok {
			return fmt.Errorf("config.%s: preset %s has no such field", f, p.Name)
		}
	}
	return nil
}

// Fill replaces {field} placeholders; Check the config first. The
// values are path-escaped, though the patterns allow nothing that needs
// it.
func Fill(tmpl string, config map[string]string) string {
	return placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		return url.PathEscape(config[m[1:len(m)-1]])
	})
}

// Resolve returns the preset with every URL filled in.
func (p Preset) Resolve(config map[string]string) Preset {
	for _, u := range []*string{&p.AuthorizeURL, &p.TokenURL, &p.RefreshURL, &p.RevokeURL, &p.APIURL} {
		*u = Fill(*u, config)
	}
	return p
}

// Scope joins scopes the way the provider expects.
func (p Preset) Scope(scopes []string) string { return strings.Join(scopes, p.ScopeSeparator) }
