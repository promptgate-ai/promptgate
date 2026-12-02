// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package auth

import (
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestKeyLevel(t *testing.T) {
	open := &Key{}
	if open.ToolLevel("github", "x") != config.AccessFull || open.Level("api:crm") != config.AccessFull {
		t.Error("no access map is full")
	}
	k := &Key{Access: map[string]config.AccessLevel{"*": config.AccessRead, "mcp:github": config.AccessWrite,
		"mcp:github/merge": config.AccessFull, "api:crm": config.AccessWrite}}
	for _, c := range []struct {
		got, want config.AccessLevel
	}{
		{k.ToolLevel("github", "merge"), config.AccessFull},
		{k.ToolLevel("github", "list"), config.AccessWrite},
		{k.ToolLevel("linear", "x"), config.AccessRead},
		{k.Level("api:crm"), config.AccessWrite},
		{k.Level("api:other"), config.AccessRead},
	} {
		if c.got != c.want {
			t.Errorf("%s, want %s", c.got, c.want)
		}
	}
}
