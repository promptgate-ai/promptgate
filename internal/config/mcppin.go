// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

// Pin modes of an MCP server (MCPServer.Pin).
const (
	PinOff = "off"
	PinLog = "log"
	PinOn  = "on"
)

// PinMode is the server's pin mode, "log" when unset.
func (s MCPServer) PinMode() string {
	if s.Pin == "" {
		return PinLog
	}
	return s.Pin
}
