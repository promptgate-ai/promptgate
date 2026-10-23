// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package upstream connects PromptGate to the MCP servers behind the
// gateway. Each server is one Conn — Streamable HTTP or a stdio child
// process — that speaks whichever protocol era the server does: it
// probes with server/discover once, falls back to an initialize session
// for legacy servers and remembers the answer.
//
// A Conn translates between eras on the way out: modern servers get the
// per-request _meta PromptGate declares for itself, legacy servers get
// none of it. Callers pass a client's params as received and get the
// server's response back; ids are the Conn's own, so many clients can
// share one connection.
package upstream

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// Info is what PromptGate knows about a connected server.
type Info struct {
	Era          mcp.Era
	Version      string             // protocol version in use
	Server       mcp.Implementation // self-reported, for display only
	Capabilities jsontext.Value
	Instructions string
}

// CallOptions tune one call.
type CallOptions struct {
	// Notify receives the notifications a server sends about this
	// request (progress, log messages) as they arrive. May be nil.
	Notify func(*mcp.Message)
	// Headers are added to an HTTP request — the Mcp-Param-* headers of
	// a tools/call. Ignored on stdio.
	Headers http.Header
}

// Conn is a connection to one MCP server.
type Conn interface {
	// Call sends a request and returns the server's response: a result
	// or a JSON-RPC error message. A Go error means the server could not
	// be reached or broke the protocol.
	Call(ctx context.Context, method string, params jsontext.Value, o CallOptions) (*mcp.Message, error)
	// Info connects if needed and describes the server.
	Info(ctx context.Context) (Info, error)
	// Close ends the session (legacy) and frees the connection.
	Close() error
	// State is what the connection knows now, without contacting the
	// server or starting a program.
	State() State
}

// State describes a connection for status pages.
type State struct {
	// Connected: the server's era is known (HTTP) or its program runs
	// (stdio).
	Connected bool
	Info      Info   // valid when Connected
	Err       string // the last failure to connect or start, if any
}

// Errors a Conn reports.
var (
	// ErrUnauthorized: the server refused the credentials PromptGate
	// sent, or wants an OAuth token the server's connection doesn't
	// have yet (promptgate oauth connect).
	ErrUnauthorized = errors.New("mcp server requires authorization")
	// ErrTooLarge: a message exceeded the configured size limit.
	ErrTooLarge = errors.New("mcp server message too large")
	// ErrProtocol: the server answered something that isn't MCP.
	ErrProtocol = errors.New("mcp server broke the protocol")
	// ErrNoVersion: the server speaks no version PromptGate does.
	ErrNoVersion = errors.New("mcp server speaks no supported protocol version")
)

// Client is how PromptGate introduces itself to servers.
var Client = mcp.Implementation{Name: "promptgate", Title: "PromptGate", Version: version.Version}

// noCapabilities: PromptGate forwards no sampling, roots or elicitation
// in v0.7, so it declares none and servers don't ask.
var noCapabilities = jsontext.Value(`{}`)

// outbound adapts a client's params to the server's era: modern servers
// get PromptGate's own per-request metadata, legacy servers none.
func outbound(params jsontext.Value, info Info) (jsontext.Value, error) {
	if info.Era == mcp.EraModern {
		p, e := mcp.EditMeta(params, mcp.ModernMeta(info.Version, Client, noCapabilities), mcp.MetaLogLevel)
		if e != nil {
			return nil, e
		}
		return p, nil
	}
	p, e := mcp.StripModernMeta(params)
	if e != nil {
		return nil, e
	}
	return p, nil
}
