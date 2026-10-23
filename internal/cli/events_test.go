// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/ops"
)

func TestEventsCommand(t *testing.T) {
	h := newHarness(t, nil)
	if code := h.run("events"); code != 0 || !strings.HasPrefix(h.out.String(), "EVENT") ||
		!strings.Contains(h.out.String(), "mcp.server_down") ||
		strings.Count(h.out.String(), "\n") != len(ops.Catalogue())+1 {
		t.Errorf("events:\n%s %s", h.out, h.err)
	}
	h.out.Reset()
	var rows []map[string]string
	if code := h.run("events", "--json"); code != 0 || json.Unmarshal(h.out.Bytes(), &rows) != nil ||
		len(rows) != len(ops.Catalogue()) || rows[0]["type"] != ops.BudgetExceeded || rows[0]["group"] != "runtime" {
		t.Errorf("events --json:\n%s", h.out)
	}
}
