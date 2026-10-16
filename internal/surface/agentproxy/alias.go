// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/json"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// systemSlot says where a route's wire format carries the system prompt.
type systemSlot int

const (
	systemNone         systemSlot = iota
	systemMessages                // OpenAI Chat: a leading {"role":"system"} message
	systemInstructions            // OpenAI Responses: top-level "instructions"
	systemTopLevel                // Anthropic Messages: top-level "system"
)

// applySelection rewrites the body for the chosen upstream: the model
// name, then (for aliases) default params and the system prompt — each
// only where the client did not set its own.
func applySelection(body []byte, model jsonsniff.Field, sel selection, slot systemSlot) ([]byte, error) {
	if model.Found {
		quoted, err := json.Marshal(sel.model)
		if err != nil {
			return nil, err
		}
		body = jsonsniff.Replace(body, model, quoted)
	}
	a := sel.alias
	if a == nil {
		return body, nil
	}
	var err error
	for _, p := range a.Params {
		if body, _, err = jsonsniff.SetIfAbsent(body, p.Key, p.Raw); err != nil {
			return nil, err
		}
	}
	if a.System == "" {
		return body, nil
	}
	return applySystem(body, a.System, slot)
}

func applySystem(body []byte, system string, slot systemSlot) ([]byte, error) {
	text, err := json.Marshal(system)
	if err != nil {
		return nil, err
	}
	switch slot {
	case systemInstructions:
		body, _, err = jsonsniff.SetIfAbsent(body, "instructions", text)
		return body, err
	case systemTopLevel:
		body, _, err = jsonsniff.SetIfAbsent(body, "system", text)
		return body, err
	case systemMessages:
		return prependSystemMessage(body, text)
	}
	return body, nil
}

// prependSystemMessage adds a system message unless one is present. Only
// the roles are decoded, and only on this alias path.
func prependSystemMessage(body, text []byte) ([]byte, error) {
	f, err := jsonsniff.Find(body, "messages")
	if err != nil || !f[0].Found {
		return body, err
	}
	var roles []struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(f[0].Raw(body), &roles); err != nil {
		return body, nil // not a message list; leave it to the provider
	}
	for _, m := range roles {
		if m.Role == "system" || m.Role == "developer" {
			return body, nil
		}
	}
	msg := append(append([]byte(`{"role":"system","content":`), text...), '}')
	return jsonsniff.PrependToArray(body, f[0], msg)
}
