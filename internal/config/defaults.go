// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import "time"

// Built-in defaults. They apply whenever neither a flag, an environment
// variable nor the config file sets a value.
const (
	DefaultListen   = "127.0.0.1:7878"
	DefaultProvider = "openai"
	DefaultStore    = "default"
	// DefaultKeysFile resolves to keys.yaml next to the config file.
	DefaultKeysFile = "default"
	// DefaultMaxBodyBytes caps request bodies (images and long contexts fit).
	DefaultMaxBodyBytes = 32 << 20
	// DefaultProviderTimeout bounds one upstream call, including streaming.
	DefaultProviderTimeout = Duration(10 * time.Minute)
	defaultReadHeader      = Duration(10 * time.Second)
	defaultShutdown        = Duration(30 * time.Second)
	defaultLogRetention    = Duration(7 * 24 * time.Hour)
	defaultStatsRetention  = Duration(90 * 24 * time.Hour)
)

// Default returns a complete config made of built-in defaults only.
func Default() *Config {
	c := &Config{}
	c.applyDefaults()
	return c
}

// applyDefaults fills every unset field in place.
func (c *Config) applyDefaults() {
	if c.Version == 0 {
		c.Version = SchemaVersion
	}
	if c.Server.Listen == "" {
		c.Server.Listen = DefaultListen
	}
	if c.Server.ReadHeaderTimeout == 0 {
		c.Server.ReadHeaderTimeout = defaultReadHeader
	}
	if c.Server.ShutdownTimeout == 0 {
		c.Server.ShutdownTimeout = defaultShutdown
	}
	if c.Server.MaxBodyBytes == 0 {
		c.Server.MaxBodyBytes = DefaultMaxBodyBytes
	}
	if c.Auth.Mode == "" {
		c.Auth.Mode = AuthAuto
	}
	if c.Auth.KeysFile == "" {
		c.Auth.KeysFile = DefaultKeysFile
	}
	if c.EndpointsDir == "" {
		c.EndpointsDir = DefaultEndpointsDir
	}
	if c.DefaultProvider == "" {
		c.DefaultProvider = DefaultProvider
	}
	if c.Providers == nil {
		c.Providers = map[string]Provider{}
	}
	for name, p := range c.Providers {
		if p.Timeout == 0 {
			p.Timeout = DefaultProviderTimeout
			c.Providers[name] = p
		}
	}
	if c.Logging.Store == "" {
		c.Logging.Store = DefaultStore
	}
	if c.Logging.Console == "" {
		c.Logging.Console = ConsoleAuto
	}
	if c.Logging.Retention == 0 {
		c.Logging.Retention = defaultLogRetention
	}
	if c.Logging.StatsRetention == 0 {
		c.Logging.StatsRetention = defaultStatsRetention
	}
	c.Surfaces.applyDefaults()
	c.MCP.applyDefaults()
	c.applyAPIDefaults()
	c.applyWebhookDefaults()
	c.applyTelemetryDefaults()
	c.Anomalies.applyDefaults()
	c.UI.applyDefaults()
	if c.Cache.MaxBytes == 0 {
		c.Cache.MaxBytes = DefaultCacheBytes
	}
	if c.Sessions.Max == 0 {
		c.Sessions.Max = DefaultMaxSessions
	}
	c.Metrics.applyDefaults()
	c.Users.applyDefaults()
}
