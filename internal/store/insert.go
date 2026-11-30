// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"strings"

	"github.com/promptgate-ai/promptgate/internal/event"
)

// rowsPerInsert rows go into one multi-row INSERT: far fewer statement
// executions per batch than one INSERT per row.
const rowsPerInsert = 32

const insertHead = `INSERT INTO requests (ts, route, provider, model, key_name, stream, status, bytes,
	ttfb_us, duration_us, input_tokens, output_tokens, cache_tokens, cost_usd, error, fallback, guard, user_id,
	endpoint, endpoint_version, route_rule, session_id, cache_hit, request_body, response_body, surface, sealed) VALUES `

// columns is the number of values per row in insertHead.
const columns = 27

var rowPlaceholders = "(" + strings.TrimSuffix(strings.Repeat("?, ", columns), ", ") + ")"

func insertSQL(rows int) string {
	return insertHead + strings.TrimSuffix(strings.Repeat(rowPlaceholders+",", rows), ",")
}

// appendRow adds the INSERT arguments of e and returns its rollup share;
// usage and cost are computed once for both.
func (w *Writer) appendRow(args []any, e event.Event) ([]any, row) {
	u, g := e.Usage(), e.Extras()
	usd, priced := w.opts.Cost(e)
	if e.Surface != event.SurfaceAI {
		usd, priced = 0, true // tool and API calls cost nothing PromptGate could price
	}
	var cost any // NULL when unpriced
	if priced {
		cost = usd
	} else {
		usd = 0 // never book an amount the cost function didn't vouch for
	}
	errText := ""
	if e.Err != nil {
		errText = e.Err.Error()
	}
	x := row{
		key: rollupKey{minute: e.Time.Unix() / 60, provider: e.Provider, model: e.Model, key: e.Key,
			endpoint: g.Endpoint},
		status: e.Status, input: u.Input, output: u.Output, cache: u.CacheRead + u.CacheWrite,
		cost: usd, priced: priced, duration: e.Duration, ttfb: e.TTFB,
	}
	return append(args, e.Time.UnixMilli(), e.Route, e.Provider, e.Model, e.Key, e.Stream, e.Status, e.Bytes,
		e.TTFB.Microseconds(), e.Duration.Microseconds(), u.Input, u.Output, x.cache, cost, errText, e.Fallback, e.Guard, e.User,
		g.Endpoint, g.EndpointVersion, g.Rule, g.Session, g.CacheHit, nilIfEmpty(g.RequestBody), nilIfEmpty(g.ResponseBody), e.Surface.String(), bodyFormat(g)), x
}

// nilIfEmpty stores NULL rather than an empty blob.
func nilIfEmpty(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// bodyFormat is the requests.sealed value of an entry's bodies.
func bodyFormat(g event.Extra) int {
	if g.BodiesSealed {
		return bodySealed
	}
	return bodyPlain
}
