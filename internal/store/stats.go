// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// groupColumns whitelists the columns Stats may group by.
var groupColumns = map[string]string{"": "''", "provider": "provider", "model": "model", "key": "key_name", "endpoint": "endpoint"}

// mcpGroupColumns are MCPStats' groups: a tool is named server/tool; a
// request that went to no single server (a list) by its method.
var mcpGroupColumns = map[string]string{"": "''", "server": "provider", "key": "key_name",
	"tool": "CASE provider WHEN '' THEN model ELSE provider || '/' || model END"}

// Stat aggregates the requests of one group.
type Stat struct {
	Group    string
	Key      string // pg_ key of a user group (UserStats)
	Requests int64
	Errors   int64 // status >= 400
	P50, P95 time.Duration
	TTFB50   time.Duration
	Input    int64
	Output   int64
	Cost     float64
	Unpriced int64 // successful requests without a price
}

// Stats aggregates requests since a point in time (minute resolution),
// optionally grouped by provider, model, key or endpoint. It reads the per-minute
// rollups, so its cost depends on the time window, not on request volume.
// Latency percentiles cover successful requests and are accurate to ±3 %.
func (r *Reader) Stats(ctx context.Context, since time.Time, by string) ([]Stat, error) {
	col, ok := groupColumns[by]
	if !ok {
		return nil, fmt.Errorf("cannot group by %q (use provider, model, key or endpoint)", by)
	}
	return r.stats(ctx, "rollups", col, since)
}

// MCPStats is Stats for the MCP gateway, optionally grouped by server,
// tool (server/tool) or key. Tokens and cost are always zero.
func (r *Reader) MCPStats(ctx context.Context, since time.Time, by string) ([]Stat, error) {
	col, ok := mcpGroupColumns[by]
	if !ok {
		return nil, fmt.Errorf("cannot group MCP requests by %q (use server, tool or key)", by)
	}
	return r.stats(ctx, "mcp_rollups", col, since)
}

// apiGroupColumns are APIStats' groups.
var apiGroupColumns = map[string]string{"": "''", "api": "provider", "method": "model", "key": "key_name"}

// APIStats is Stats for the API Gateway, optionally grouped by API,
// method or key. Tokens and cost are always zero.
func (r *Reader) APIStats(ctx context.Context, since time.Time, by string) ([]Stat, error) {
	col, ok := apiGroupColumns[by]
	if !ok {
		return nil, fmt.Errorf("cannot group API requests by %q (use api, method or key)", by)
	}
	return r.stats(ctx, "api_rollups", col, since)
}

func (r *Reader) stats(ctx context.Context, table, col string, since time.Time) ([]Stat, error) {
	q := fmt.Sprintf(`SELECT %s, requests, errors, input_tokens, output_tokens, cost_usd, unpriced, dur_hist, ttfb_hist
		FROM %s WHERE minute >= ?`, col, table)
	rows, err := r.db.QueryContext(ctx, q, since.Unix()/60)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type group struct {
		s         Stat
		dur, ttfb Hist
	}
	groups := map[string]*group{}
	for rows.Next() {
		var (
			name            string
			s               Stat
			durRaw, ttfbRaw []byte
		)
		if err := rows.Scan(&name, &s.Requests, &s.Errors, &s.Input, &s.Output, &s.Cost, &s.Unpriced, &durRaw, &ttfbRaw); err != nil {
			return nil, err
		}
		dur, err := DecodeHist(durRaw)
		if err != nil {
			return nil, err
		}
		ttfb, err := DecodeHist(ttfbRaw)
		if err != nil {
			return nil, err
		}
		g := groups[name]
		if g == nil {
			g = &group{s: Stat{Group: name}, dur: Hist{}, ttfb: Hist{}}
			groups[name] = g
		}
		g.s.Requests += s.Requests
		g.s.Errors += s.Errors
		g.s.Input += s.Input
		g.s.Output += s.Output
		g.s.Cost += s.Cost
		g.s.Unpriced += s.Unpriced
		g.dur.Merge(dur)
		g.ttfb.Merge(ttfb)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Stat, 0, len(groups))
	for _, g := range groups {
		g.s.P50, g.s.P95, g.s.TTFB50 = g.dur.Quantile(50), g.dur.Quantile(95), g.ttfb.Quantile(50)
		out = append(out, g.s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Requests != out[j].Requests {
			return out[i].Requests > out[j].Requests
		}
		return out[i].Group < out[j].Group
	})
	return out, nil
}
