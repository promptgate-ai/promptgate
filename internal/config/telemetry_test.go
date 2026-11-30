// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
)

func TestTelemetry(t *testing.T) {
	cfg, _, err := Load(Options{Path: write(t, "telemetry:\n  otlp:\n    endpoint: http://otel:4318\n"+
		"    headers: { Authorization: \"Bearer ${OTLP_TOKEN}\" }\n    traces: { sample: 0.25 }\n"),
		Getenv: func(k string) string { return map[string]string{"OTLP_TOKEN": "tok"}[k] }})
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.Telemetry
	if !o.On() || o.ServiceName != "promptgate" || o.OTLP.Protocol != "http/protobuf" ||
		o.OTLP.Traces.SampleRate() != 0.25 || o.OTLP.Headers["Authorization"] != "Bearer tok" {
		t.Fatalf("%v %+v", err, o)
	}
	if !o.Traced() || !o.MetricsOn() || o.LogsOn() || o.OTLP.Metrics.Interval.Std() != DefaultOTLPMetricsInterval.Std() {
		t.Errorf("defaults: traces and metrics on, logs off, 60s: %+v", o)
	}
	if cfg, _, _ := Load(Options{Path: write(t, "")}); cfg.Telemetry.On() || cfg.Telemetry.OTLP.Traces.SampleRate() != 1 ||
		cfg.Telemetry.Traced() || cfg.Telemetry.MetricsOn() {
		t.Errorf("off by default: %+v", cfg.Telemetry)
	}
	cfg, _, err = Load(Options{Path: write(t, "telemetry:\n  otlp:\n    endpoint: http://otel:4318\n"+
		"    traces: { enabled: false }\n    metrics: { enabled: false }\n    logs: { enabled: true }\n")})
	if err != nil || cfg.Telemetry.Traced() || cfg.Telemetry.MetricsOn() || !cfg.Telemetry.LogsOn() {
		t.Errorf("each signal on its own: %v %+v", err, cfg.Telemetry)
	}
	for want, body := range map[string]string{
		"must be an absolute http(s) URL":   "telemetry:\n  otlp: { endpoint: otel:4318 }\n",
		"credentials in the URL":            "telemetry:\n  otlp: { endpoint: \"http://u:p@otel:4318\" }\n",
		"/v1/traces is appended":            "telemetry:\n  otlp: { endpoint: \"http://otel:4318/v1/traces\" }\n",
		"gRPC isn't supported":              "telemetry:\n  otlp: { endpoint: \"http://otel:4318\", protocol: grpc }\n",
		"is not a header name":              "telemetry:\n  otlp: { endpoint: \"http://otel:4318\", headers: { \"A b\": c } }\n",
		"otlp.traces.sample: between 0 and": "telemetry:\n  otlp: { endpoint: \"http://otel:4318\", traces: { sample: 2 } }\n",
		"otlp.metrics.interval: between":    "telemetry:\n  otlp: { endpoint: \"http://otel:4318\", metrics: { interval: 1s } }\n",
	} {
		if _, _, err := Load(Options{Path: write(t, body)}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", body, err, want)
		}
	}
}
