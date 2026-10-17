// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"strconv"
	"strings"
)

// DefaultFallbackOn is when an alias moves on to its next fallback unless
// it sets fallback_on itself.
var DefaultFallbackOn = []string{"429", "5xx", "unreachable"}

// Trigger decides which upstream failures move a request on to the next
// fallback. It is built from fallback_on entries: an exact status ("529"),
// a class ("5xx") or "unreachable" (no response at all).
type Trigger struct {
	classes     [6]bool // index = status / 100
	codes       map[int]bool
	Unreachable bool
}

// ParseTrigger parses fallback_on; nil or empty means DefaultFallbackOn.
func ParseTrigger(on []string) (Trigger, error) {
	if len(on) == 0 {
		on = DefaultFallbackOn
	}
	t := Trigger{codes: map[int]bool{}}
	for _, s := range on {
		s = strings.ToLower(strings.TrimSpace(s))
		switch {
		case s == "unreachable":
			t.Unreachable = true
		case len(s) == 3 && s[1:] == "xx" && (s[0] == '4' || s[0] == '5'):
			t.classes[s[0]-'0'] = true
		default:
			code, err := strconv.Atoi(s)
			if err != nil || code < 400 || code > 599 {
				return t, fmt.Errorf("fallback_on: %q is not a 4xx/5xx status, a class (5xx) or unreachable", s)
			}
			t.codes[code] = true
		}
	}
	return t, nil
}

// Status reports whether an upstream response with this status triggers
// a fallback.
func (t Trigger) Status(code int) bool {
	if code < 400 || code > 599 {
		return false
	}
	return t.classes[code/100] || t.codes[code]
}
