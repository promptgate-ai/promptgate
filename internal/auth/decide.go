// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package auth

import (
	"errors"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Errors returned by Decide. Callers map them to 401.
var (
	ErrMissingKey     = errors.New("missing API key: send a provider key or a pg_ key")
	ErrInvalidKey     = errors.New("invalid or revoked pg_ key")
	ErrPassthroughOff = errors.New("this gateway only accepts pg_ keys")
	ErrManagedOff     = errors.New("this gateway only accepts your own provider key")
)

// Decision is the outcome of authenticating one request.
type Decision struct {
	// Managed is set for a verified pg_ key: the server-side provider key
	// is used and the key's restrictions apply.
	Managed *Key
	// PassKey is the caller's own provider key, forwarded as-is.
	PassKey string
}

// Credential extracts the caller's key from the usual headers:
// `Authorization: Bearer …` (OpenAI SDKs), `x-api-key` (Anthropic SDKs)
// and `api-key` (Azure-style clients).
func Credential(h http.Header) string {
	if v := h.Get("Authorization"); v != "" {
		if len(v) > 7 && strings.EqualFold(v[:7], "bearer ") {
			return strings.TrimSpace(v[7:])
		}
		return ""
	}
	if v := h.Get("X-Api-Key"); v != "" {
		return strings.TrimSpace(v)
	}
	return strings.TrimSpace(h.Get("Api-Key"))
}

// Decide applies the auth mode to a credential.
func Decide(mode config.AuthMode, cred string, keys *KeyStore) (Decision, error) {
	if cred == "" {
		return Decision{}, ErrMissingKey
	}
	if strings.HasPrefix(cred, KeyPrefix) {
		if mode == config.AuthPassthrough {
			return Decision{}, ErrManagedOff
		}
		k, ok := keys.Lookup(cred)
		if !ok {
			return Decision{}, ErrInvalidKey
		}
		return Decision{Managed: k}, nil
	}
	if mode == config.AuthKeys {
		return Decision{}, ErrPassthroughOff
	}
	return Decision{PassKey: cred}, nil
}
