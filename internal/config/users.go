// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"slices"
	"strings"
)

// UserPolicy says what a key does with the user id a request names.
type UserPolicy string

// User policies. The zero value behaves like UsersOptional.
const (
	// UsersOptional attributes a request to the user it names, if any.
	UsersOptional UserPolicy = "optional"
	// UsersRequired rejects requests that name no user.
	UsersRequired UserPolicy = "required"
	// UsersIgnore drops user ids: for keys held by end users themselves,
	// who could otherwise claim any id.
	UsersIgnore UserPolicy = "ignore"
)

// User id sources, in the default order.
const (
	UserSourceHeader    = "header"    // users.header, X-PromptGate-User by default
	UserSourceOpenAI    = "openai"    // body safety_identifier, then user
	UserSourceAnthropic = "anthropic" // body metadata.user_id
)

// Modes for users.log and users.forward.
const (
	UserIDPlain  = "plain"
	UserIDHashed = "hashed"
	UserIDOff    = "off"
)

// Users configures end-user attribution: which end user of an app or
// agent a request is for, read per request from a header or from the
// provider's own body fields.
type Users struct {
	// Sources are read in order; the first valid id wins. Unset means
	// all three, an empty list turns attribution off.
	Sources []string `yaml:"sources"`
	// Header is the request header holding the id.
	Header    string `yaml:"header"`
	MaxLength int    `yaml:"max_length"`
	// Log is plain or hashed (HMAC with HashKey) for the request log.
	Log     string `yaml:"log"`
	HashKey string `yaml:"hash_key"`
	// Forward sets the provider's own user field: off, hashed or plain.
	Forward string `yaml:"forward"`
	// Passthrough is the policy for requests with a provider key.
	Passthrough UserPolicy `yaml:"passthrough"`
}

// User attribution defaults.
const (
	DefaultUserHeader    = "X-PromptGate-User"
	DefaultUserMaxLength = 128
	maxUserMaxLength     = 1024
	minUserHashKey       = 16
)

func (u *Users) applyDefaults() {
	if u.Sources == nil {
		u.Sources = []string{UserSourceHeader, UserSourceOpenAI, UserSourceAnthropic}
	}
	if u.Header == "" {
		u.Header = DefaultUserHeader
	}
	if u.MaxLength == 0 {
		u.MaxLength = DefaultUserMaxLength
	}
	if u.Log == "" {
		u.Log = UserIDPlain
	}
	if u.Forward == "" {
		u.Forward = UserIDOff
	}
	if u.Passthrough == "" {
		u.Passthrough = UsersOptional
	}
}

// credentialHeaders carry keys; a user id must never be read from them.
var credentialHeaders = []string{"authorization", "x-api-key", "api-key", "cookie"}

func (u Users) validate() []error {
	var errs []error
	seen := map[string]bool{}
	for _, s := range u.Sources {
		switch {
		case s != UserSourceHeader && s != UserSourceOpenAI && s != UserSourceAnthropic:
			errs = append(errs, fmt.Errorf("users.sources: %q is not one of header, openai, anthropic", s))
		case seen[s]:
			errs = append(errs, fmt.Errorf("users.sources: %q listed twice", s))
		}
		seen[s] = true
	}
	if !isToken(u.Header) || slices.Contains(credentialHeaders, strings.ToLower(u.Header)) {
		errs = append(errs, fmt.Errorf("users.header: %q is not a usable header name", u.Header))
	}
	if u.MaxLength < 1 || u.MaxLength > maxUserMaxLength {
		errs = append(errs, fmt.Errorf("users.max_length: must be 1–%d", maxUserMaxLength))
	}
	if u.Log != UserIDPlain && u.Log != UserIDHashed {
		errs = append(errs, fmt.Errorf("users.log: %q is not one of plain, hashed", u.Log))
	}
	if u.Forward != UserIDOff && u.Forward != UserIDPlain && u.Forward != UserIDHashed {
		errs = append(errs, fmt.Errorf("users.forward: %q is not one of off, hashed, plain", u.Forward))
	}
	if (u.Log == UserIDHashed || u.Forward == UserIDHashed) && len(u.HashKey) < minUserHashKey {
		errs = append(errs, fmt.Errorf("users.hash_key: at least %d characters are required when log or forward is hashed", minUserHashKey))
	}
	if err := u.Passthrough.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("users.passthrough: %w", err))
	}
	return errs
}

// validateRequiredUsers rejects "required" when no source is read: every
// request would fail.
func (c *Config) validateRequiredUsers() []error {
	if len(c.Users.Sources) > 0 {
		return nil
	}
	const why = "required needs at least one entry in users.sources"
	var errs []error
	if c.Users.Passthrough == UsersRequired {
		errs = append(errs, fmt.Errorf("users.passthrough: %s", why))
	}
	for i, k := range c.Keys {
		if k.Users == UsersRequired {
			errs = append(errs, fmt.Errorf("keys[%d] (%s): users: %s", i, k.Name, why))
		}
	}
	return errs
}

// Validate reports a policy other than optional, required, ignore or
// unset.
func (p UserPolicy) Validate() error {
	switch p {
	case "", UsersOptional, UsersRequired, UsersIgnore:
		return nil
	}
	return fmt.Errorf("%q is not one of optional, required, ignore", p)
}

// isToken reports an RFC 9110 header field name.
func isToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0) {
			return false
		}
	}
	return true
}

// ValidUserID reports whether id may name a user: 1–max bytes of
// letters, digits and . _ : @ + - | / = — enough for UUIDs, numeric ids,
// "auth0|abc", e-mail-shaped ids and base64, nothing that breaks a log
// line or a header.
func ValidUserID(id string, max int) bool {
	if id == "" || len(id) > max {
		return false
	}
	for i := 0; i < len(id); i++ {
		if !userIDByte[id[i]] {
			return false
		}
	}
	return true
}

var userIDByte = func() (t [256]bool) {
	for c := 0; c < 256; c++ {
		t[c] = c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c != 0 && strings.IndexByte("._:@+-|/=", byte(c)) >= 0
	}
	return t
}()
