// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package event

import (
	"testing"

	"github.com/promptgate-ai/promptgate/internal/usage"
)

func TestUsage(t *testing.T) {
	if (Event{}).Usage() != (usage.Usage{}) {
		t.Error("no tap, no usage")
	}
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(`{"usage":{"prompt_tokens":3,"completion_tokens":4}}`))
	if u := (Event{Tap: tap}).Usage(); u.Input != 3 || u.Output != 4 {
		t.Errorf("usage = %+v", u)
	}
}

func TestFanout(t *testing.T) {
	var a, b int
	Fanout()(Event{})
	Fanout(nil, func(Event) { a++ })(Event{})
	Fanout(func(Event) { a++ }, nil, func(Event) { b++ })(Event{})
	if a != 2 || b != 1 {
		t.Errorf("a=%d b=%d", a, b)
	}
}
