// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/audit"
)

func TestAuditChainAndExport(t *testing.T) {
	h := newHarness(t, "/ui")
	c := h.signIn("admin", testPassword)
	_ = h.trail.Record(context.Background(), audit.Entry{Actor: "cli", Action: "key.created", Detail: "=evil()"})
	_, body := h.do("GET", "/ui/settings/audit?actor=cli", c, nil)
	if !strings.Contains(body, "The chain is intact") || !strings.Contains(body, "Head #") ||
		!strings.Contains(body, `href="/ui/settings/audit/export?actor=cli&amp;format=csv"`) {
		t.Fatalf("page:\n%s", body)
	}
	res, csv := h.do("GET", "/ui/settings/audit/export?format=csv&actor=cli", c, nil)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/csv; charset=utf-8" ||
		!strings.Contains(res.Header.Get("Content-Disposition"), `filename="promptgate-audit-`) ||
		strings.Count(csv, "\n") != 2 || !strings.Contains(csv, "'=evil()") {
		t.Fatalf("csv %d %v:\n%s", res.StatusCode, res.Header, csv)
	}
	res, jl := h.do("GET", "/ui/settings/audit/export?format=jsonl", c, nil)
	if res.StatusCode != 200 || !strings.Contains(jl, `"mac":"`) {
		t.Fatalf("jsonl %d:\n%s", res.StatusCode, jl)
	}
	if res, _ := h.do("GET", "/ui/settings/audit/export?format=xml", c, nil); res.StatusCode != 404 {
		t.Errorf("unknown format: %d", res.StatusCode)
	}
	if rows := h.audited(1); rows[0].Action != "audit.exported" || rows[0].Actor != "ui:admin" || rows[0].Detail == "" {
		t.Errorf("export not recorded: %+v", rows)
	}

	db, err := sql.Open("sqlite", h.db)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DELETE FROM audit WHERE seq = 2`); err != nil {
		t.Fatal(err)
	}
	_, body = h.do("GET", "/ui/settings/audit", c, nil)
	if !strings.Contains(body, `class="alert err"`) || !strings.Contains(body, "broken at entry #2") {
		t.Fatalf("tampered page:\n%s", body)
	}
}
