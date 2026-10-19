// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package identity names the end user a request is for. Apps send the id
// per request — in the X-PromptGate-User header or in the provider's own
// body fields (OpenAI safety_identifier / user, Anthropic
// metadata.user_id) — and each key decides whether ids are optional,
// required or ignored.
package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Source is where a user id was found.
type Source uint8

// Sources.
const (
	None Source = iota
	Header
	OpenAI
	Anthropic
)

func (s Source) String() string {
	return [...]string{"", "header", "openai", "anthropic"}[s]
}

// User is the end user a request is for; the zero value is nobody.
type User struct {
	ID     string
	Source Source
}

// Errors returned by From; callers answer them with 400. Both are
// wrapped with a message telling the client what to send.
var (
	ErrRequired = errors.New("this key requires a user id")
	ErrInvalid  = errors.New("invalid user id")
)

// Resolver reads user ids as one users config describes. It is
// immutable and safe for concurrent use.
type Resolver struct {
	header      string // canonical form, for a map lookup without allocation
	sources     []Source
	body        bool // a body source is enabled
	maxLen      int
	logHashed   bool
	forward     string
	key         []byte
	passthrough config.UserPolicy
	required    error
	invalid     error
}

// New builds a resolver from a validated config.
func New(u config.Users) *Resolver {
	r := &Resolver{header: http.CanonicalHeaderKey(u.Header), maxLen: u.MaxLength,
		logHashed: u.Log == config.UserIDHashed, forward: u.Forward, key: []byte(u.HashKey), passthrough: u.Passthrough}
	var how []string
	for _, s := range u.Sources {
		switch s {
		case config.UserSourceHeader:
			r.sources = append(r.sources, Header)
			how = append(how, "the "+u.Header+" header")
		case config.UserSourceOpenAI:
			r.sources, r.body = append(r.sources, OpenAI), true
			how = append(how, "the OpenAI user or safety_identifier field")
		case config.UserSourceAnthropic:
			r.sources, r.body = append(r.sources, Anthropic), true
			how = append(how, "the Anthropic metadata.user_id field")
		}
	}
	r.required = fmt.Errorf("%w: send it in %s", ErrRequired, strings.Join(how, ", or "))
	r.invalid = fmt.Errorf("%w in %s: use 1–%d characters of A–Z a–z 0–9 . _ : @ + - | / =", ErrInvalid, u.Header, u.MaxLength)
	return r
}

// Header is the canonical name of the user id header. It is never
// forwarded to a provider, whether or not it is a source.
func (r *Resolver) Header() string { return r.header }

// Enabled reports whether any source is read.
func (r *Resolver) Enabled() bool { return len(r.sources) > 0 }

// Policy is the user policy for a request: the key's own for a pg_ key,
// users.passthrough for a provider key (managed == nil).
func (r *Resolver) Policy(managed *auth.Key) config.UserPolicy {
	p := r.passthrough
	if managed != nil {
		p = managed.Users
	}
	if p == "" {
		return config.UsersOptional
	}
	return p
}

// BodyFields are the top-level members a user id is read from. Callers
// that sniff the body anyway look them up in the same pass and hand
// them to FromFields.
var BodyFields = []string{"safety_identifier", "user", "metadata"}

// From returns the user a request names; see FromFields.
func (r *Resolver) From(h http.Header, body []byte, policy config.UserPolicy) (User, error) {
	var fields [3]jsonsniff.Field
	if r.body && len(body) > 0 && jsonsniff.FindInto(body, fields[:], BodyFields...) != nil {
		fields = [3]jsonsniff.Field{}
	}
	return r.FromFields(h, body, &fields, policy)
}

// FromFields returns the user a request names, reading the sources in
// order; the first valid id wins. fields locate BodyFields in body. An
// invalid header is an error — it is the PromptGate API — while an
// invalid body value belongs to the provider: it is skipped and
// forwarded unchanged.
func (r *Resolver) FromFields(h http.Header, body []byte, fields *[3]jsonsniff.Field, policy config.UserPolicy) (User, error) {
	if policy == config.UsersIgnore {
		return User{}, nil
	}
	for _, s := range r.sources {
		var id string
		switch s {
		case Header:
			vs := h[r.header]
			if len(vs) == 0 {
				continue
			}
			if len(vs) > 1 || !config.ValidUserID(vs[0], r.maxLen) {
				return User{}, r.invalid
			}
			return User{ID: vs[0], Source: Header}, nil
		case OpenAI:
			if id = r.valid(body, fields[0]); id == "" {
				id = r.valid(body, fields[1])
			}
		case Anthropic:
			id = r.metadataUser(body, fields[2])
		}
		if id != "" {
			return User{ID: id, Source: s}, nil
		}
	}
	if policy == config.UsersRequired {
		return User{}, r.required
	}
	return User{}, nil
}

func (r *Resolver) valid(doc []byte, f jsonsniff.Field) string {
	if id, ok := f.String(doc); ok && config.ValidUserID(id, r.maxLen) {
		return id
	}
	return ""
}

// metadataUser reads user_id from the metadata object.
func (r *Resolver) metadataUser(doc []byte, f jsonsniff.Field) string {
	if !f.Found {
		return ""
	}
	raw := f.Raw(doc)
	var g [1]jsonsniff.Field
	if jsonsniff.FindInto(raw, g[:], "user_id") != nil {
		return ""
	}
	return r.valid(raw, g[0])
}

// Logged is the form of the id stored in the request log: the id itself,
// or its keyed hash with users.log: hashed.
func (r *Resolver) Logged(u User) string {
	if u.ID == "" || !r.logHashed {
		return u.ID
	}
	return r.hash(u.ID)
}

// Forwarded is the id set in the provider's own user field, or "" when
// users.forward is off.
func (r *Resolver) Forwarded(u User) string {
	switch {
	case u.ID == "" || r.forward == config.UserIDOff:
		return ""
	case r.forward == config.UserIDHashed:
		return r.hash(u.ID)
	}
	return u.ID
}

// hash is "u_" plus 64 bits of HMAC-SHA256: stable for one hash_key,
// not reversible without it, short enough for logs and provider fields.
func (r *Resolver) hash(id string) string {
	m := hmac.New(sha256.New, r.key)
	m.Write([]byte(id))
	return "u_" + hex.EncodeToString(m.Sum(nil)[:8])
}
