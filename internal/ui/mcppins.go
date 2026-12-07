// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// MCPPins is what an MCPPanel that keeps tool pins offers besides: the
// pins and the changes waiting, and accepting them.
type MCPPins interface {
	Pins(ctx context.Context, server string) ([]MCPPin, error)
	// AcceptPin makes a changed definition the pinned one; tool ""
	// accepts every changed tool of the server. It returns the tools.
	AcceptPin(ctx context.Context, server, tool, by string) ([]string, error)
}

// ErrNothingWaiting is AcceptPin's answer when no change waits.
var ErrNothingWaiting = errors.New("no changed definition is waiting")

// MCPPin is one pinned tool.
type MCPPin struct {
	Server, Tool    string
	Seen, Accepted  time.Time
	AcceptedBy      string
	Pinned, Changed []byte // the definitions as JSON; Changed nil: nothing waits
	ChangedAt       time.Time
}

// pinRow is a pin as the server page shows it.
type pinRow struct {
	Tool, State, Since, Full string
	Waiting                  bool
	Diff                     []textdiff.Line
}

// pinsSection is the server page's tool pins.
type pinsSection struct {
	Mode    string // off, log, on
	Live    bool   // the gateway keeps pins (a request log)
	Rows    []pinRow
	Waiting int
	Error   string
}

func (u *UI) mcpPins(ctx context.Context, name string, sc config.MCPServer) pinsSection {
	sec := pinsSection{Mode: sc.PinMode()}
	pp, ok := u.opts.MCP.(MCPPins)
	if !ok || u.opts.MCP == nil || sec.Mode == config.PinOff {
		return sec
	}
	sec.Live = true
	pins, err := pp.Pins(ctx, name)
	if err != nil {
		sec.Error = err.Error()
		return sec
	}
	now := u.now()
	var waiting, rest []pinRow
	for _, p := range pins {
		r := pinRow{Tool: p.Tool, State: "pinned", Since: since(p.Seen, now), Full: p.Seen.Format("2006-01-02 15:04:05 MST")}
		if !p.Accepted.IsZero() {
			r.State, r.Since, r.Full = "accepted by "+p.AcceptedBy, since(p.Accepted, now), p.Accepted.Format("2006-01-02 15:04:05 MST")
		}
		if p.Changed == nil {
			rest = append(rest, r)
			continue
		}
		r.Waiting, r.State = true, "changed"
		r.Since, r.Full = since(p.ChangedAt, now), p.ChangedAt.Format("2006-01-02 15:04:05 MST")
		r.Diff = textdiff.Hunks(textdiff.Lines(configedit.Lines(indentJSON(p.Pinned)), configedit.Lines(indentJSON(p.Changed))), 3)
		waiting = append(waiting, r)
	}
	sec.Rows, sec.Waiting = append(waiting, rest...), len(waiting)
	return sec
}

// indentJSON lays a definition out one member per line, for the diff.
func indentJSON(raw []byte) []byte {
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") != nil {
		return raw
	}
	return b.Bytes()
}

// mcpAccept accepts the changed definition of one tool (form field
// tool) or of all of a server's tools.
func (u *UI) mcpAccept(w http.ResponseWriter, r *http.Request, s *session, name string) {
	pp, ok := u.opts.MCP.(MCPPins)
	if !ok || u.opts.MCP == nil {
		http.Error(w, "the gateway isn't running in this process", http.StatusConflict)
		return
	}
	tools, err := pp.AcceptPin(r.Context(), name, r.PostFormValue("tool"), "ui:"+s.user)
	if errors.Is(err, ErrNothingWaiting) {
		u.redirect(w, r, "/mcp/"+name)
		return
	}
	if err != nil {
		u.fail(w, "mcp accept", err)
		return
	}
	for _, t := range tools {
		u.audit(r, s.user, "tool.accepted", name+"/"+t)
	}
	u.redirect(w, r, "/mcp/"+name+"?done=accept")
}
