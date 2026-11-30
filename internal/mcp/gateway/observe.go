// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"errors"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/tracectx"
)

// call is what the request log learns about one request on its way.
type call struct {
	server, name    string // the server and its tool, prompt or resource
	status          int    // set where the error code alone can't tell
	guard           string // what guardrails found, both directions
	saved, drySaved int64  // token saver bytes
	err             error  // what the log shows when the response can't tell
}

// errToolFailed marks a tool result with isError: the call worked, the
// tool reported a failure.
var errToolFailed = errors.New("the tool reported an error")

// record emits the request's log event. Pings and discovery are not
// logged: agents send them constantly and they never reach a server.
func (g *Gateway) record(rq *req, m *mcp.Message, c *call, resp *mcp.Message, start time.Time) {
	if g.opts.Observe == nil || m.Method == mcp.MethodPing || m.Method == mcp.MethodDiscover {
		return
	}
	e := event.Event{Time: start, Route: m.Method, Provider: c.server, Model: c.name, Key: rq.key.Name,
		Surface: event.SurfaceMCP, Status: c.status, Duration: time.Since(start), Guard: c.guard, Saved: c.saved, DrySaved: c.drySaved}
	if e.Model == "" {
		e.Model = m.Method
	}
	if rq.trace != nil { // its own span: a legacy batch shares the POST's context
		tc := *rq.trace
		tc.Span = tracectx.NewSpanID()
		e.Trace = &tc
	}
	if resp.Kind() == mcp.KindError {
		e.Err = errors.New(resp.Error.Message)
		if e.Status == 0 {
			e.Status = statusOf(resp.Error.Code)
		}
	} else {
		e.Bytes = int64(len(resp.Result))
		if e.Status == 0 {
			e.Status = http.StatusOK
		}
		if m.Method == mcp.MethodToolsCall && isError(resp.Result) {
			e.Err = errToolFailed
		}
	}
	if c.err != nil {
		e.Err = c.err
	}
	g.opts.Observe(e)
}

// statusOf is the HTTP-style status the log shows for an error: 4xx for
// the agent's mistakes, 500 for an error the server answered with.
func statusOf(code int64) int {
	switch code {
	case codeRateLimited:
		return http.StatusTooManyRequests
	case mcp.CodeMethodNotFound, mcp.CodeResourceNotFound:
		return http.StatusNotFound
	case mcp.CodeParseError, mcp.CodeInvalidRequest, mcp.CodeInvalidParams,
		mcp.CodeHeaderMismatch, mcp.CodeMissingRequiredClientCapability, mcp.CodeUnsupportedProtocolVersion:
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func isError(result []byte) bool {
	var f [1]jsonsniff.Field
	return jsonsniff.FindInto(result, f[:], "isError") == nil && f[0].Found && f[0].Bool(result)
}
