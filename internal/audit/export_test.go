// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package audit

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestExport(t *testing.T) {
	l, _ := openLog(t, Options{})
	ctx := context.Background()
	_ = l.Record(ctx, Entry{Actor: "ui:admin", Action: "auth.login_failed", Detail: "=cmd|' /C calc'!A0", IP: "10.0.0.1"})
	_ = l.Record(ctx, Entry{Actor: "cli", Action: "key.created", Detail: "ci in keys.yaml"})

	var buf bytes.Buffer
	n, err := l.Export(ctx, &buf, FormatJSONL, store.AuditFilter{})
	if err != nil || n != 2 {
		t.Fatalf("jsonl %d %v", n, err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var first Record
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil || first.Seq != 1 || first.Action != "auth.login_failed" ||
		len(first.MAC) != 64 || first.Prev != "" || !strings.HasSuffix(first.Time, "Z") {
		t.Fatalf("first %+v %v", first, err)
	}
	var second Record
	_ = json.Unmarshal([]byte(lines[1]), &second)
	if second.Prev != first.MAC {
		t.Fatal("the export carries the chain")
	}

	buf.Reset()
	if n, err := l.Export(ctx, &buf, FormatCSV, store.AuditFilter{Action: "key.*"}); err != nil || n != 1 {
		t.Fatalf("csv %d %v", n, err)
	}
	rows, _ := csv.NewReader(&buf).ReadAll()
	if len(rows) != 2 || strings.Join(rows[0], ",") != "seq,time,actor,action,detail,ip,legacy,prev,mac" || rows[1][3] != "key.created" {
		t.Fatalf("csv %v", rows)
	}
	buf.Reset()
	_, _ = l.Export(ctx, &buf, FormatCSV, store.AuditFilter{Action: "auth.*"})
	if !strings.Contains(buf.String(), "'=cmd") {
		t.Fatalf("a typed name must not become a formula: %s", buf.String())
	}
	if _, err := l.Export(ctx, &buf, "xml", store.AuditFilter{}); err == nil {
		t.Fatal("unknown format accepted")
	}
	if got := FileName("csv", time.Date(2026, 10, 23, 15, 4, 0, 0, time.UTC)); got != "promptgate-audit-20261023-1504.csv" {
		t.Fatal(got)
	}
}

func TestCell(t *testing.T) {
	for in, want := range map[string]string{"=1+1": "'=1+1", "+x": "'+x", "-x": "'-x", "@x": "'@x", "ok": "ok", "": ""} {
		if got := cell(in); got != want {
			t.Errorf("cell(%q) = %q", in, got)
		}
	}
}
