// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"net/url"
	"strings"
	"time"
)

// DefaultServiceName names PromptGate in traces, metrics and logs.
const DefaultServiceName = "promptgate"

// Telemetry exports traces, metrics and logs with the OpenTelemetry
// protocol. Off until otlp.endpoint is set.
type Telemetry struct {
	OTLP OTLP `yaml:"otlp" json:"otlp"`
	// ServiceName is service.name on everything exported; default
	// promptgate.
	ServiceName string `yaml:"service_name,omitempty" json:"service_name,omitempty"`
}

// OTLP is where telemetry goes, and how.
type OTLP struct {
	// Endpoint is the collector's OTLP/HTTP base URL, e.g.
	// http://otel-collector:4318; /v1/traces is appended.
	Endpoint string `yaml:"endpoint,omitempty" json:"endpoint,omitempty"`
	// Protocol is http/protobuf (default) or http/json.
	Protocol string `yaml:"protocol,omitempty" json:"protocol,omitempty"`
	// Headers go with every export, e.g. a vendor's API key.
	Headers map[string]string `yaml:"headers,omitempty" json:"-"`
	Traces  OTLPTraces        `yaml:"traces" json:"traces"`
	Metrics OTLPMetrics       `yaml:"metrics" json:"metrics"`
	Logs    OTLPLogs          `yaml:"logs" json:"logs"`
}

// DefaultOTLPMetricsInterval is how often metrics are pushed.
const DefaultOTLPMetricsInterval = Duration(60 * time.Second)

// OTLPMetrics pushes the Prometheus metrics (see metrics.md) as OTLP
// metrics, whether or not metrics.listen serves them too.
type OTLPMetrics struct {
	Enabled  *bool    `yaml:"enabled,omitempty" json:"enabled,omitempty"` // default true
	Interval Duration `yaml:"interval,omitempty" json:"interval,omitempty"`
}

// OTLPLogs sends every request as a log record, linked to its span.
type OTLPLogs struct {
	Enabled bool `yaml:"enabled,omitempty" json:"enabled,omitempty"` // default false
}

// On reports whether metrics are pushed.
func (m OTLPMetrics) On() bool { return m.Enabled == nil || *m.Enabled }

// OTLPTraces configures the span per request.
type OTLPTraces struct {
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"` // default true
	// Sample is the share of requests traced, 0 to 1; default 1. A
	// request that comes with a sampled traceparent is always traced.
	Sample *float64 `yaml:"sample,omitempty" json:"sample,omitempty"`
}

// On reports whether telemetry is exported at all.
func (t Telemetry) On() bool { return t.OTLP.Endpoint != "" }

// Traced reports whether requests get spans (and trace context).
func (t Telemetry) Traced() bool {
	return t.On() && (t.OTLP.Traces.Enabled == nil || *t.OTLP.Traces.Enabled)
}

// MetricsOn and LogsOn report the other two signals.
func (t Telemetry) MetricsOn() bool { return t.On() && t.OTLP.Metrics.On() }
func (t Telemetry) LogsOn() bool    { return t.On() && t.OTLP.Logs.Enabled }

// SampleRate is the configured share, 1 when unset.
func (t OTLPTraces) SampleRate() float64 {
	if t.Sample == nil {
		return 1
	}
	return *t.Sample
}

func (c *Config) applyTelemetryDefaults() {
	if c.Telemetry.ServiceName == "" {
		c.Telemetry.ServiceName = DefaultServiceName
	}
	if c.Telemetry.OTLP.Protocol == "" {
		c.Telemetry.OTLP.Protocol = "http/protobuf"
	}
	if c.Telemetry.OTLP.Metrics.Interval == 0 {
		c.Telemetry.OTLP.Metrics.Interval = DefaultOTLPMetricsInterval
	}
}

func (c *Config) validateTelemetry() []error {
	t := c.Telemetry
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf("telemetry."+format, args...)) }
	if t.OTLP.Endpoint != "" {
		u, err := url.Parse(t.OTLP.Endpoint)
		switch {
		case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
			add("otlp.endpoint %q must be an absolute http(s) URL like http://otel-collector:4318", t.OTLP.Endpoint)
		case u.User != nil:
			add("otlp.endpoint: credentials in the URL are not allowed — use otlp.headers with ${ENV}")
		case strings.HasSuffix(strings.TrimSuffix(u.Path, "/"), "/v1/traces"):
			add("otlp.endpoint: give the base URL — /v1/traces is appended")
		}
	}
	if p := t.OTLP.Protocol; p != "http/protobuf" && p != "http/json" {
		add("otlp.protocol %q: http/protobuf or http/json (gRPC isn't supported)", p)
	}
	for _, h := range sortedKeys(t.OTLP.Headers) {
		switch {
		case !headerToken.MatchString(h):
			add("otlp.headers: %q is not a header name", h)
		case strings.ContainsFunc(t.OTLP.Headers[h], func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }):
			add("otlp.headers.%s: the value contains control characters (CR, LF, …)", h)
		}
	}
	if i := t.OTLP.Metrics.Interval; i < Duration(10*time.Second) || i > Duration(time.Hour) {
		add("otlp.metrics.interval: between 10s and 1h")
	}
	if s := t.OTLP.Traces.SampleRate(); s < 0 || s > 1 {
		add("otlp.traces.sample: between 0 and 1, got %v", s)
	}
	return errs
}
