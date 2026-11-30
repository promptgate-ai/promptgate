// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// logTools read the request log.
var logTools = map[string]bool{"stats": true, "logs": true, "budgets": true, "anomalies": true, "oauth_connections": true}

const maxLogRows = 100

func init() {
	register(tool{name: "stats", desc: "Requests, errors, latency (p50/p95), tokens and cost over a window, optionally grouped. " +
		"surface mcp covers MCP gateway requests (by server, tool or key), surface api API Gateway requests (by api, method or key).",
		schema: `{"type":"object","properties":{` +
			`"since":{"type":"string","description":"window, e.g. 1h, 24h (default), 7d"},` +
			`"by":{"type":"string","enum":["provider","model","key","endpoint","server","tool","api","method"]},` +
			`"surface":{"type":"string","enum":["ai","mcp","api"],"description":"ai (default): model requests"}}}`,
		run: stats})
	register(tool{name: "logs", desc: fmt.Sprintf("Recent requests from the request log, newest first (at most %d).", maxLogRows),
		schema: `{"type":"object","properties":{` +
			`"limit":{"type":"integer","minimum":1,"maximum":100},"since":{"type":"string"},` +
			`"before":{"type":"integer","description":"only requests with a lower id: next_before of the previous page"},` +
			`"provider":{"type":"string"},"model":{"type":"string"},"key":{"type":"string"},"endpoint":{"type":"string"},` +
			`"status":{"type":"string","description":"a code like 429 or a class like 5xx"},` +
			`"surface":{"type":"string","enum":["ai","mcp","api"]}}}`,
		run: logs})
	register(tool{name: "budgets", desc: "Spend against every configured budget, today and this month.",
		schema: `{"type":"object","properties":{}}`, run: budgets})
	register(tool{name: "anomalies", desc: "Endpoint anomalies (error rate, latency, spend) the gateway recorded.",
		schema: `{"type":"object","properties":{"since":{"type":"string","description":"default 24h"}}}`, run: anomalies})
}

func stats(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	var a struct{ Since, By, Surface string }
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	from, err := since(a.Since, 24*time.Hour, c.o.Now())
	if err != nil {
		return nil, err
	}
	r, err := c.reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var rows []store.Stat
	switch {
	case a.Surface == "mcp" || a.By == "server" || a.By == "tool":
		rows, err = r.MCPStats(ctx, from, a.By)
	case a.Surface == "api" || a.By == "api" || a.By == "method":
		rows, err = r.APIStats(ctx, from, a.By)
	default:
		rows, err = r.Stats(ctx, from, a.By)
	}
	if err != nil {
		return nil, err
	}
	type row struct {
		Group    string  `json:"group,omitzero"`
		Requests int64   `json:"requests"`
		Errors   int64   `json:"errors"`
		P50Ms    float64 `json:"p50_ms"`
		P95Ms    float64 `json:"p95_ms"`
		Input    int64   `json:"input_tokens"`
		Output   int64   `json:"output_tokens"`
		CostUSD  float64 `json:"cost_usd"`
	}
	out := []row{}
	for _, s := range rows {
		out = append(out, row{s.Group, s.Requests, s.Errors, ms(s.P50), ms(s.P95), s.Input, s.Output, s.Cost})
	}
	return map[string]any{"since": from, "rows": out}, nil
}

func logs(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	var a struct {
		Limit                                                  int
		Before                                                 int64
		Since, Provider, Model, Key, Endpoint, Status, Surface string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if a.Limit <= 0 || a.Limit > maxLogRows {
		a.Limit = min(max(a.Limit, 20), maxLogRows)
	}
	f := store.Filter{Provider: a.Provider, Model: a.Model, Key: a.Key, Endpoint: a.Endpoint, Status: a.Status, Surface: a.Surface,
		BeforeID: a.Before}
	if a.Since != "" {
		from, err := since(a.Since, 0, c.o.Now())
		if err != nil {
			return nil, err
		}
		f.Since = from
	}
	if err := f.Validate(); err != nil {
		return nil, argError{err}
	}
	r, err := c.reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	rows, err := r.Recent(ctx, f, a.Limit)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID         int64     `json:"id"`
		Time       time.Time `json:"time"`
		Surface    string    `json:"surface"`
		Route      string    `json:"route"`
		Provider   string    `json:"provider"`
		Model      string    `json:"model"`
		Key        string    `json:"key,omitzero"`
		User       string    `json:"user,omitzero"`
		Endpoint   string    `json:"endpoint,omitzero"`
		Status     int       `json:"status"`
		DurationMs float64   `json:"duration_ms"`
		Input      int64     `json:"input_tokens"`
		Output     int64     `json:"output_tokens"`
		CostUSD    *float64  `json:"cost_usd"`
		Error      string    `json:"error,omitzero"`
		Guard      string    `json:"guard,omitzero"`
	}
	out := []row{}
	for _, x := range rows {
		out = append(out, row{x.ID, x.Time, x.Surface, x.Route, x.Provider, x.Model, x.Key, x.User, x.Endpoint, x.Status,
			ms(x.Duration), x.Input + x.Cache, x.Output, x.Cost, x.Error, x.Guard})
	}
	page := map[string]any{"requests": out}
	if len(out) == a.Limit {
		page["next_before"] = out[len(out)-1].ID // there may be more
	}
	return page, nil
}

func budgets(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	if err := decode(args, &struct{}{}); err != nil {
		return nil, err
	}
	r, err := c.reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	lines, err := budget.Status(ctx, r, c.o.Snapshot().Config, c.o.Now(), 10)
	if err != nil {
		return nil, err
	}
	if lines == nil {
		lines = []budget.Line{}
	}
	return map[string]any{"budgets": lines}, nil
}

func anomalies(ctx context.Context, c *Control, _ Caller, args jsontext.Value) (any, error) {
	var a struct{ Since string }
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	from, err := since(a.Since, 24*time.Hour, c.o.Now())
	if err != nil {
		return nil, err
	}
	r, err := c.reader()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	list, err := r.Anomalies(ctx, from)
	if err != nil {
		return nil, err
	}
	type row struct {
		Window    time.Time `json:"window"`
		Endpoint  string    `json:"endpoint"`
		Signal    string    `json:"signal"`
		Value     float64   `json:"value"`
		Usual     float64   `json:"usual"`
		Threshold float64   `json:"threshold"`
		Requests  int64     `json:"requests"`
	}
	out := []row{}
	for _, x := range list {
		out = append(out, row{x.Bucket, x.Endpoint, x.Signal, x.Value, x.Median, x.Threshold, x.Requests})
	}
	return map[string]any{"anomalies": out}, nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
