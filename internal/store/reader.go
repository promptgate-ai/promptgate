// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

// ErrNoRow means no logged request has that id (or it was pruned).
var ErrNoRow = errors.New("no logged request with that id — it may be older than logging.retention")

// ErrNoLog means no request has been logged at that path yet.
var ErrNoLog = errors.New("no request log yet — start the gateway and send a request")

// Row is one logged request.
type Row struct {
	ID       int64
	Time     time.Time
	Route    string
	Provider string
	Model    string
	Key      string
	Stream   bool
	Status   int
	Bytes    int64
	TTFB     time.Duration
	Duration time.Duration
	Input    int64
	Output   int64
	Cache    int64
	Cost     *float64 // nil when unpriced
	Error    string
	Fallback string // failed attempts before the answer
	Guard    string // guardrail findings
	User     string // end user, as logged
	// Endpoint and EndpointVersion name the AI Gateway endpoint.
	Endpoint, EndpointVersion string
	Rule                      string // endpoint route that picked the model
	Session                   string // endpoint session
	CacheHit                  bool   // served from the endpoint cache
	// Surface is "ai" for model traffic, "mcp" for the MCP gateway (then
	// Route is the method, Provider the server and Model the tool) or
	// "api" for the API Gateway (Route the path, Provider the API and
	// Model the HTTP method).
	Surface string
}

// Filter narrows Recent. Zero values match everything.
type Filter struct {
	Since    time.Time
	Provider string
	Model    string
	Key      string
	User     string // as logged: hash it first with users.log: hashed
	Endpoint string
	Session  string
	Surface  string // "ai", "mcp" or "api"
	// Status is an exact code ("429") or a class ("2xx", "4xx", "5xx").
	Status string
	// Follow returns only rows with an id above AfterID, oldest first.
	Follow  bool
	AfterID int64
	// BeforeID returns only rows with an id below it, for paging back.
	BeforeID int64
}

// Reader opens the log read-only; it never interferes with the writer.
type Reader struct {
	db     *sql.DB
	sealer Sealer // opens encrypted bodies; nil reads rows only
}

// SetSealer gives r the key for encrypted bodies (Get); call it before
// r is shared.
func (r *Reader) SetSealer(s Sealer) { r.sealer = s }

// OpenReader opens an existing log.
func OpenReader(path string) (*Reader, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoLog
	}
	db, err := open(path, true)
	if err != nil {
		return nil, err
	}
	return &Reader{db: db}, nil
}

// Close releases the connection.
func (r *Reader) Close() error { return r.db.Close() }

const rowCols = `id, ts, route, provider, model, key_name, stream, status, bytes, ttfb_us, duration_us,
	input_tokens, output_tokens, cache_tokens, cost_usd, error, fallback, guard, user_id, endpoint, endpoint_version, route_rule, session_id, cache_hit, surface`

// Recent returns up to limit rows, newest first — or, with Follow set,
// the rows after AfterID, oldest first.
func (r *Reader) Recent(ctx context.Context, f Filter, limit int) ([]Row, error) {
	where, args, err := f.sql()
	if err != nil {
		return nil, err
	}
	order := "DESC"
	if f.Follow {
		order = "ASC"
	}
	q := fmt.Sprintf(`SELECT %s FROM requests %s ORDER BY id %s LIMIT ?`, rowCols, where, order)
	rows, err := r.db.QueryContext(ctx, q, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var row Row
		var ts, ttfb, dur int64
		if err := rows.Scan(&row.ID, &ts, &row.Route, &row.Provider, &row.Model, &row.Key, &row.Stream,
			&row.Status, &row.Bytes, &ttfb, &dur, &row.Input, &row.Output, &row.Cache, &row.Cost, &row.Error, &row.Fallback, &row.Guard, &row.User,
			&row.Endpoint, &row.EndpointVersion, &row.Rule, &row.Session,
			&row.CacheHit, &row.Surface); err != nil {
			return nil, err
		}
		row.Time = time.UnixMilli(ts)
		row.TTFB, row.Duration = time.Duration(ttfb)*time.Microsecond, time.Duration(dur)*time.Microsecond
		out = append(out, row)
	}
	return out, rows.Err()
}

// Validate reports a filter Recent would refuse, e.g. a bad status.
func (f Filter) Validate() error {
	_, _, err := f.sql()
	return err
}

func (f Filter) sql() (string, []any, error) {
	var conds []string
	var args []any
	add := func(cond string, v any) { conds = append(conds, cond); args = append(args, v) }
	if !f.Since.IsZero() {
		add("ts >= ?", f.Since.UnixMilli())
	}
	if f.Provider != "" {
		add("provider = ?", f.Provider)
	}
	if f.Model != "" {
		add("model = ?", f.Model)
	}
	if f.Key != "" {
		add("key_name = ?", f.Key)
	}
	if f.User != "" {
		add("user_id = ?", f.User)
	}
	if f.Endpoint != "" {
		add("endpoint = ?", f.Endpoint)
	}
	if f.Session != "" {
		add("session_id = ?", f.Session)
	}
	switch f.Surface {
	case "":
	case "ai", "mcp", "api":
		add("surface = ?", f.Surface)
	default:
		return "", nil, fmt.Errorf("invalid surface %q (use ai, mcp or api)", f.Surface)
	}
	if f.Follow {
		add("id > ?", f.AfterID)
	}
	if f.BeforeID > 0 {
		add("id < ?", f.BeforeID)
	}
	switch s := strings.ToLower(f.Status); {
	case s == "":
	case len(s) == 3 && s[1:] == "xx" && s[0] >= '1' && s[0] <= '5':
		lo := int(s[0]-'0') * 100
		conds = append(conds, "status >= ? AND status < ?")
		args = append(args, lo, lo+100)
	default:
		var code int
		if _, err := fmt.Sscanf(s, "%d", &code); err != nil || code < 100 || code > 599 {
			return "", nil, fmt.Errorf("invalid status filter %q (use e.g. 429 or 5xx)", f.Status)
		}
		add("status = ?", code)
	}
	if len(conds) == 0 {
		return "", nil, nil
	}
	return "WHERE " + strings.Join(conds, " AND "), args, nil
}
