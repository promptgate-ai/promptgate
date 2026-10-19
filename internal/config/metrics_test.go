// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"slices"
	"strings"
	"testing"
)

func TestMetricsDefaultsAndYAML(t *testing.T) {
	d := Default().Metrics
	if d.Enabled() || d.UserLabel || d.Path != "/metrics" || d.MaxSeries != DefaultMetricsMaxSeries || !slices.Equal(d.Buckets, DefaultBuckets) {
		t.Errorf("defaults = %+v", d)
	}
	path := write(t, `metrics:
  listen: 127.0.0.1:9464
  path: /prom
  token: ${TOK}
  max_series: 50
  user_label: true
  buckets: [0.5, 1, 5]
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(map[string]string{"TOK": "t0k"})})
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Metrics
	if !m.Enabled() || m.Listen != "127.0.0.1:9464" || m.Path != "/prom" || m.Token != "t0k" || m.MaxSeries != 50 || !m.UserLabel || len(m.Buckets) != 3 {
		t.Errorf("metrics = %+v", m)
	}
	if (Metrics{Listen: "off"}).Enabled() {
		t.Error(`"off" disables metrics`)
	}
}

func TestMetricsOverride(t *testing.T) {
	path := write(t, "metrics:\n  listen: 127.0.0.1:9000\n")
	cfg, _, err := Load(Options{Path: path, Getenv: env(map[string]string{EnvMetrics: "127.0.0.1:9100"})})
	if err != nil || cfg.Metrics.Listen != "127.0.0.1:9100" {
		t.Errorf("env: %v %v", cfg.Metrics.Listen, err)
	}
	cfg, _, err = Load(Options{Path: path, Getenv: env(map[string]string{EnvMetrics: "127.0.0.1:9100"}),
		Flags: Overrides{Metrics: "off"}})
	if err != nil || cfg.Metrics.Enabled() {
		t.Errorf("flag: %v %v", cfg.Metrics.Listen, err)
	}
}

func TestMetricsInvalid(t *testing.T) {
	bad := map[string]string{
		"metrics.listen: \"nope\" is not host:port": "metrics:\n  listen: nope\n",
		"must differ from server.listen":            "server:\n  listen: 127.0.0.1:7000\nmetrics:\n  listen: 127.0.0.1:7000\n",
		"must start with /":                         "metrics:\n  path: metrics\n",
		"max_series: must be at least 1":            "metrics:\n  max_series: -1\n",
		"strictly increasing":                       "metrics:\n  buckets: [1, 0.5]\n",
		"positive":                                  "metrics:\n  buckets: [0, 1]\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	both := "server:\n  listen: 127.0.0.1:0\nmetrics:\n  listen: 127.0.0.1:0\n"
	if _, _, err := Load(Options{Path: write(t, both), Getenv: env(nil)}); err != nil {
		t.Errorf("port 0 picks two free ports: %v", err)
	}
}
