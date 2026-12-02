// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package config defines the YAML schema of promptgate.yaml and loads it
// with the precedence flag → environment → file → built-in default.
//
// A loaded Config is immutable by convention: the server shares one
// snapshot across goroutines and swaps it atomically on reload.
package config

// SchemaVersion is the only config version this build understands.
const SchemaVersion = 1

// Config is the root of promptgate.yaml.
type Config struct {
	Version         int                 `yaml:"version"`
	Server          Server              `yaml:"server"`
	Auth            Auth                `yaml:"auth"`
	DefaultProvider string              `yaml:"default_provider"`
	Providers       map[string]Provider `yaml:"providers"`
	Models          map[string]Model    `yaml:"models"`
	Keys            []Key               `yaml:"keys"`
	Limits          Limits              `yaml:"limits"`
	Budgets         Budgets             `yaml:"budgets"`
	Users           Users               `yaml:"users"`
	Surfaces        Surfaces            `yaml:"surfaces"`
	Sessions        Sessions            `yaml:"sessions"`
	Cache           Cache               `yaml:"cache"`
	Anomalies       Anomalies           `yaml:"anomalies"`
	// Endpoints are the AI Gateway's named prompts, keyed by slug.
	Endpoints map[string]Endpoint `yaml:"endpoints"`
	// EndpointsDir holds one <slug>.yaml per endpoint; "default" is
	// endpoints/ next to the config file.
	EndpointsDir string     `yaml:"endpoints_dir"`
	Guardrails   Guardrails `yaml:"guardrails"`
	// MCP is the MCP gateway's servers.
	MCP MCP `yaml:"mcp"`
	// APIs are the API Gateway's HTTP APIs, keyed by name.
	APIs     map[string]API `yaml:"apis"`
	Security Security       `yaml:"security"`
	OAuth    OAuth          `yaml:"oauth"`
	Logging  Logging        `yaml:"logging"`
	Audit    Audit          `yaml:"audit"`
	// Webhooks deliver operational events, keyed by name.
	Webhooks map[string]Webhook `yaml:"webhooks"`
	Metrics  Metrics            `yaml:"metrics"`
	// Telemetry exports traces with OpenTelemetry (OTLP/HTTP).
	Telemetry Telemetry `yaml:"telemetry"`
	UI        UI        `yaml:"ui"`
	// Pricing adds or overrides prices, keyed "provider/model" (provider
	// = preset name such as openai, anthropic, groq).
	Pricing map[string]Price `yaml:"pricing"`
}

// Model is an alias clients request by name ("fast" or "promptgate:fast").
// It pins a provider and model and can add a system prompt and request
// parameters; values the client sends itself always win.
type Model struct {
	Provider string `yaml:"provider"`
	Model    string `yaml:"model"`
	// System is used when the request carries no system prompt of its own.
	System string `yaml:"system"`
	// Params are top-level request fields set when absent, e.g.
	// temperature or max_tokens, in the provider's own naming.
	Params map[string]any `yaml:"params"`
	// Fallbacks are tried in order when the upstream fails before sending
	// a response: another alias ("fast") or "provider:model".
	Fallbacks []string `yaml:"fallbacks"`
	// FallbackOn lists the failures that trigger a fallback; default
	// 429, 5xx and unreachable.
	FallbackOn []string `yaml:"fallback_on"`
}

// Price is USD per million tokens.
type Price struct {
	Input      float64 `yaml:"input"`
	Output     float64 `yaml:"output"`
	CacheRead  float64 `yaml:"cache_read"`
	CacheWrite float64 `yaml:"cache_write"`
}

// Server configures the listener.
type Server struct {
	// Listen is the host:port the proxy binds to.
	Listen string `yaml:"listen"`
	// ReadHeaderTimeout bounds how long a client may take to send headers.
	ReadHeaderTimeout Duration `yaml:"read_header_timeout"`
	// ShutdownTimeout bounds graceful shutdown of in-flight requests.
	ShutdownTimeout Duration `yaml:"shutdown_timeout"`
	// MaxBodyBytes caps the size of a request body.
	MaxBodyBytes int64 `yaml:"max_body_bytes"`
	// TrustedProxies are the reverse proxies (IPs or CIDRs) whose
	// X-Forwarded-For names the client; empty trusts none.
	TrustedProxies []string `yaml:"trusted_proxies"`
}

// AuthMode selects how inbound requests are authenticated.
type AuthMode string

// Supported auth modes.
const (
	// AuthAuto passes provider keys through and maps pg_ keys to
	// server-side provider keys. Requests without a key are rejected.
	AuthAuto AuthMode = "auto"
	// AuthPassthrough only accepts the caller's own provider key.
	AuthPassthrough AuthMode = "passthrough"
	// AuthKeys only accepts pg_ keys.
	AuthKeys AuthMode = "keys"
)

// Auth configures inbound authentication.
type Auth struct {
	Mode AuthMode `yaml:"mode"`
	// KeysFile holds pg_ keys managed by `promptgate keys`; "default" is
	// keys.yaml next to the config file. Keys may also be listed inline.
	KeysFile string `yaml:"keys_file"`
}

// Key is a pg_ access key. Only its SHA-256 hash is stored.
type Key struct {
	Name string `yaml:"name"`
	// Hash is "sha256:<hex>" of the full key.
	Hash string `yaml:"hash"`
	// Providers restricts the key to these providers; empty allows all.
	Providers []string `yaml:"providers,omitempty"`
	// Endpoints restricts the key to these AI Gateway endpoints; empty
	// allows all.
	Endpoints []string `yaml:"endpoints,omitempty"`
	// MCP restricts the key to these MCP servers ("github") or single
	// tools ("github/create_issue"); empty allows all.
	MCP []string `yaml:"mcp,omitempty"`
	// APIs restricts the key to these API Gateway APIs; empty allows all.
	APIs []string `yaml:"apis,omitempty"`
	// Access is what the key may do — read, write or full — per MCP
	// server or tool ("mcp:github", "mcp:github/merge_pull_request"), per
	// API ("api:crm") and for everything else ("*"); unset is full.
	Access map[string]AccessLevel `yaml:"access,omitempty"`
	// Approve holds MCP tool calls that write (write) or delete (delete)
	// until a person says yes; unset or off: never.
	Approve AccessClass `yaml:"approve,omitempty"`
	// Users is what the key does with user ids: optional (default),
	// required or ignore.
	Users UserPolicy `yaml:"users,omitempty"`
	// Control lets the key use PromptGate's own MCP tools: none
	// (default), read (stats, logs, config) or write (keys, endpoints,
	// limits, budgets too).
	Control ControlLevel `yaml:"control,omitempty"`
	// Disabled revokes the key without deleting it.
	Disabled bool `yaml:"disabled,omitempty"`
}

// Provider configures one upstream. Entries inherit from the catalogue
// preset of the same name (or the one named in Preset) and override it
// field by field.
type Provider struct {
	Preset  string            `yaml:"preset"`
	Type    string            `yaml:"type"`
	BaseURL string            `yaml:"base_url"`
	APIKey  string            `yaml:"api_key"`
	Headers map[string]string `yaml:"headers"`
	Timeout Duration          `yaml:"timeout"`
}

// Logging configures the request log.
type Logging struct {
	// Store is the SQLite file; "default" resolves to the OS data dir.
	Store string `yaml:"store"`
	// Bodies stores request and response bodies when true.
	Bodies bool `yaml:"bodies"`
	// Retention is how long log rows are kept.
	Retention Duration `yaml:"retention"`
	// StatsRetention is how long per-minute aggregates are kept. They
	// feed `promptgate stats` and restore budgets after a restart.
	StatsRetention Duration `yaml:"stats_retention"`
	// Console prints one line per request: auto (only in a terminal),
	// on or off. Services run without a terminal and stay quiet.
	Console ConsoleMode `yaml:"console"`
}

// ConsoleMode controls per-request terminal output.
type ConsoleMode string

// Console modes.
const (
	ConsoleAuto ConsoleMode = "auto"
	ConsoleOn   ConsoleMode = "on"
	ConsoleOff  ConsoleMode = "off"
)
