// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package audit

import (
	"context"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// Export formats.
const (
	FormatJSONL = "jsonl"
	FormatCSV   = "csv"
)

// Record is an exported entry: every field, the chain's included, so a
// copy can be checked against the trail later.
type Record struct {
	Seq    int64  `json:"seq"`
	Time   string `json:"time"` // RFC 3339, UTC, milliseconds
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Detail string `json:"detail"`
	IP     string `json:"ip"`
	Legacy bool   `json:"legacy"`
	Prev   string `json:"prev"` // hex
	MAC    string `json:"mac"`  // hex
}

// RecordOf converts an entry.
func RecordOf(r store.AuditRow) Record {
	return Record{Seq: r.Seq, Time: r.Time.UTC().Format("2006-01-02T15:04:05.000Z07:00"), Actor: r.Actor,
		Action: r.Action, Detail: r.Detail, IP: r.IP, Legacy: r.Legacy, Prev: hex.EncodeToString(r.Prev),
		MAC: hex.EncodeToString(r.MAC)}
}

var csvHeader = []string{"seq", "time", "actor", "action", "detail", "ip", "legacy", "prev", "mac"}

// Export writes the entries matching f, oldest first, as JSON lines or
// CSV, and returns how many it wrote.
func (l *Log) Export(ctx context.Context, w io.Writer, format string, f store.AuditFilter) (int, error) {
	n := 0
	switch format {
	case FormatJSONL:
		enc := json.NewEncoder(w)
		err := l.Each(ctx, f, func(r store.AuditRow) error {
			n++
			return enc.Encode(RecordOf(r))
		})
		return n, err
	case FormatCSV:
		cw := csv.NewWriter(w)
		if err := cw.Write(csvHeader); err != nil {
			return 0, err
		}
		err := l.Each(ctx, f, func(r store.AuditRow) error {
			n++
			x := RecordOf(r)
			return cw.Write([]string{strconv.FormatInt(x.Seq, 10), x.Time, cell(x.Actor), cell(x.Action), cell(x.Detail),
				cell(x.IP), strconv.FormatBool(x.Legacy), x.Prev, x.MAC})
		})
		cw.Flush()
		if err == nil {
			err = cw.Error()
		}
		return n, err
	}
	return 0, fmt.Errorf("unknown format %q (jsonl or csv)", format)
}

// cell keeps a spreadsheet from reading a value as a formula: the
// detail of a failed sign-in is whatever name someone typed.
func cell(s string) string {
	if s != "" && (s[0] == '=' || s[0] == '+' || s[0] == '-' || s[0] == '@' || s[0] == '\t' || s[0] == '\r') {
		return "'" + s
	}
	return s
}

// FileName names an export file: promptgate-audit-20261023-1504.csv.
func FileName(format string, now time.Time) string {
	return "promptgate-audit-" + now.Format("20060102-1504") + "." + format
}
