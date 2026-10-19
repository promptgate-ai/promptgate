// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// forwardUser sets the provider's own end-user field to id (users.forward),
// so its abuse detection can act on one user instead of the whole API
// key. Only OpenAI and Anthropic get it: OpenAI-compatible providers
// differ, and some reject fields they don't know. A value the client set
// itself is kept, and so is an Anthropic metadata object. A body that
// isn't a JSON object goes out as it came: forwarding never fails a
// request.
//
// id is called only when a field is set: hashing costs a microsecond.
func forwardUser(body []byte, p *catalog.Provider, path string, id func() string) []byte {
	if len(body) == 0 || p.Type != "openai" && p.Type != "anthropic" {
		return body
	}
	v := id()
	if v == "" {
		return body
	}
	raw, _ := json.Marshal(v) // a string always marshals
	switch p.Type {
	case "openai":
		var key string
		switch path {
		case "/chat/completions", "/responses":
			key = "safety_identifier"
		case "/embeddings", "/completions":
			key = "user"
		default:
			return body
		}
		var own [2]jsonsniff.Field
		if err := jsonsniff.FindInto(body, own[:], "safety_identifier", "user"); err != nil || own[0].Found || own[1].Found {
			return body
		}
		if out, _, err := jsonsniff.SetIfAbsent(body, key, raw); err == nil {
			return out
		}
	case "anthropic":
		if path != "/messages" {
			return body
		}
		if out, _, err := jsonsniff.SetIfAbsent(body, "metadata", append(append([]byte(`{"user_id":`), raw...), '}')); err == nil {
			return out
		}
	}
	return body
}

// forwardedUser is the id for the provider's user field, "" when
// users.forward is off.
func (x *exchange) forwardedUser() string { return x.snap.Users.Forwarded(x.user) }
