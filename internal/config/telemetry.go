// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"net/url"
	"strings"
)

// DefaultServiceName names PromptGate in traces, metrics and logs.
const DefaultServiceName = "promptgate"

// Telemetry exports traces (and, later, metrics and logs) with the
// OpenTelemetry protocol. Off until otlp.endpoint is set.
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
}

// OTLPTraces configures the span per request.
type OTLPTraces struct {
	// Sample is the share of requests traced, 0 to 1; default 1. A
	// request that comes with a sampled traceparent is always traced.
	Sample *float64 `yaml:"sample,omitempty" json:"sample,omitempty"`
}

// On reports whether telemetry is exported at all.
func (t Telemetry) On() bool { return t.OTLP.Endpoint != "" }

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
	if s := t.OTLP.Traces.SampleRate(); s < 0 || s > 1 {
		add("otlp.traces.sample: between 0 and 1, got %v", s)
	}
	return errs
}
