// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestPrintRowsShowsGuard(t *testing.T) {
	rows := []store.Row{
		{Time: time.Now(), Status: 200, Provider: "openai", Guard: "pii: masked email"},
		{Time: time.Now(), Status: 422, Guard: "secrets: blocked aws_access_key", Error: "Request blocked by guardrail secrets"},
	}
	var table, js bytes.Buffer
	_ = printRows(&table, rows, false)
	lines := strings.Split(strings.TrimSpace(table.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "pii: masked email") || strings.Contains(lines[1], "secrets: blocked") {
		t.Errorf("table:\n%s", table.String())
	}
	if _ = printRows(&js, rows, true); !strings.Contains(js.String(), `"guard":"pii: masked email"`) {
		t.Errorf("json: %s", js.String())
	}
}

func TestPrintRowsShowsFallback(t *testing.T) {
	rows := []store.Row{{Time: time.Now(), Status: 200, Provider: "openai", Model: "gpt-4o", Fallback: "anthropic 529"}}
	var table, js bytes.Buffer
	if err := printRows(&table, rows, false); err != nil || !strings.Contains(table.String(), "after anthropic 529") {
		t.Errorf("table: %q %v", table.String(), err)
	}
	if err := printRows(&js, rows, true); err != nil || !strings.Contains(js.String(), `"fallback":"anthropic 529"`) {
		t.Errorf("json: %q %v", js.String(), err)
	}
}
