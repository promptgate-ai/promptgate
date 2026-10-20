// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

// Environment variables that override config file values.
const (
	EnvListen   = "PROMPTGATE_LISTEN"
	EnvProvider = "PROMPTGATE_PROVIDER"
	EnvAuthMode = "PROMPTGATE_AUTH_MODE"
	EnvConsole  = "PROMPTGATE_CONSOLE"
	EnvMetrics  = "PROMPTGATE_METRICS_LISTEN"
	EnvUI       = "PROMPTGATE_UI_LISTEN"
)

// Overrides holds values that replace config file settings. Empty fields
// leave the underlying value untouched. The same type serves environment
// variables and command-line flags; only the precedence differs.
type Overrides struct {
	Listen   string
	Provider string
	AuthMode string
	Console  string
	Metrics  string // metrics.listen
	UI       string // ui.listen; "off" disables the UI
}

// FromEnv reads the PROMPTGATE_* override variables.
func FromEnv(getenv func(string) string) Overrides {
	return Overrides{
		Listen:   getenv(EnvListen),
		Provider: getenv(EnvProvider),
		AuthMode: getenv(EnvAuthMode),
		Console:  getenv(EnvConsole),
		Metrics:  getenv(EnvMetrics),
		UI:       getenv(EnvUI),
	}
}

func (o Overrides) apply(c *Config) {
	if o.Listen != "" {
		c.Server.Listen = o.Listen
	}
	if o.Provider != "" {
		c.DefaultProvider = o.Provider
	}
	if o.AuthMode != "" {
		c.Auth.Mode = AuthMode(o.AuthMode)
	}
	if o.Console != "" {
		c.Logging.Console = ConsoleMode(o.Console)
	}
	if o.Metrics != "" {
		c.Metrics.Listen = o.Metrics
	}
	if o.UI != "" {
		on := o.UI != "off"
		c.UI.Enabled = &on
		if on {
			c.UI.Listen, c.UI.Mount = o.UI, ""
		}
	}
}
