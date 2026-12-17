// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package builtin registers PromptGate's own guardrails. Each file is
// one guard; importing the package makes them available by name.
package builtin

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// Orders: request checks run first, then cheap content checks.
const (
	orderPolicy = 10 * iota
	orderSize
	orderTransform
	orderKeywords
	orderInjection
	orderSecrets
	orderPII
)

func init() {
	// Who and when, not what: refused with 403, like v1.
	guard.Register(guard.Spec{Name: "ip_allowlist", Order: orderPolicy, Status: http.StatusForbidden,
		Actions: []guard.Action{guard.Block, guard.Log}, New: newIPAllowlist, Settings: ipAllowlist{},
		Lists: &guard.ListSpec{Into: []string{"allow", "deny"}, Needed: true}})
	guard.Register(guard.Spec{Name: "time_window", Order: orderPolicy + 1, Status: http.StatusForbidden,
		Actions: []guard.Action{guard.Block, guard.Log}, New: newTimeWindow, Settings: timeWindow{}})
	guard.Register(guard.Spec{Name: "length", Order: orderSize,
		Actions: []guard.Action{guard.Block, guard.Log}, New: newLength, Settings: length{}})
	guard.Register(guard.Spec{Name: "token_saver", Order: orderTransform,
		Actions: []guard.Action{guard.Apply, guard.Log},
		Roles:   []string{guard.RoleTool}, New: newTokenSaver, Settings: tokenSaver{}})
	guard.Register(guard.Spec{Name: "keywords", Order: orderKeywords,
		Actions: []guard.Action{guard.Block, guard.Mask, guard.Log},
		Roles:   []string{guard.RoleUser}, New: newKeywords, Settings: keywords{},
		Lists: &guard.ListSpec{Into: []string{"words"}, Needed: true}})
	guard.Register(guard.Spec{Name: "prompt_injection", Order: orderInjection,
		Actions: []guard.Action{guard.Block, guard.Mask, guard.Log},
		Roles:   []string{guard.RoleUser}, New: newInjection, Settings: injection{},
		Lists: &guard.ListSpec{Into: []string{"custom"}, Item: injectionItem}})
	guard.Register(guard.Spec{Name: "prompt_injection_contextual", Order: orderInjection + 1, Read: true,
		Actions: []guard.Action{guard.Mask, guard.Block, guard.Log},
		Roles:   []string{guard.RoleUser, guard.RoleTool}, New: newInjectionContextual, Settings: contextual{}})
	guard.Register(guard.Spec{Name: "secrets", Order: orderSecrets,
		Actions: []guard.Action{guard.Block, guard.Mask, guard.Log}, New: newSecrets, Settings: secrets{}})
	guard.Register(guard.Spec{Name: "pii_contextual", Order: orderPII + 1,
		Actions: []guard.Action{guard.Mask, guard.Block, guard.Log},
		Roles:   []string{guard.RoleUser}, New: newContextual, Settings: contextual{}})
	guard.Register(guard.Spec{Name: "commands", Order: orderPolicy, Answers: true,
		Actions: []guard.Action{guard.Block, guard.Log}, New: newCommands, Settings: commands{}})
	guard.Register(guard.Spec{Name: "pii", Order: orderPII,
		Actions: []guard.Action{guard.Mask, guard.Block, guard.Log}, New: newPII, Settings: pii{},
		Lists: &guard.ListSpec{Into: []string{"allow"}}})
}

// injectionItem makes a list entry a custom phrase: one per line, in
// the phrase syntax, reported as the source's kind ("custom" without).
func injectionItem(_, kind, entry string) any {
	if kind == "" {
		kind = "custom"
	}
	return map[string]any{"kind": kind, "phrase": entry}
}

// length limits the characters of content in one request.
type length struct {
	MinChars int `yaml:"min_chars"`
	MaxChars int `yaml:"max_chars"`
}

func newLength(settings map[string]any) (any, error) {
	var l length
	if err := guard.Decode(settings, &l); err != nil {
		return nil, err
	}
	switch {
	case l.MinChars < 0 || l.MaxChars < 0:
		return nil, errors.New("min_chars and max_chars must not be negative")
	case l.MinChars == 0 && l.MaxChars == 0:
		return nil, errors.New("set max_chars, min_chars or both")
	case l.MaxChars > 0 && l.MinChars > l.MaxChars:
		return nil, errors.New("min_chars must not exceed max_chars")
	}
	return l, nil
}

func (l length) CheckSize(chars int) (kind, msg string) {
	switch {
	case l.MaxChars > 0 && chars > l.MaxChars:
		return "too_long", fmt.Sprintf("Request blocked: input too long (%d characters, max %d).", chars, l.MaxChars)
	case chars < l.MinChars:
		return "too_short", fmt.Sprintf("Request blocked: input too short (%d characters, min %d).", chars, l.MinChars)
	}
	return "", ""
}
