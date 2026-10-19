// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"fmt"
	"strings"
)

// Metrics configures the Prometheus endpoint. It runs on its own
// listener so scrapers never share a port with API traffic.
type Metrics struct {
	// Listen is the host:port of the metrics endpoint; empty or "off"
	// disables it.
	Listen string `yaml:"listen"`
	// Path the metrics are served on.
	Path string `yaml:"path"`
	// Token, when set, must be sent as "Authorization: Bearer <token>".
	Token string `yaml:"token"`
	// MaxSeries caps the label combinations per metric; further ones
	// are folded into a single "_overflow" series. Model names come from
	// clients, so this bounds memory.
	MaxSeries int `yaml:"max_series"`
	// UserLabel adds the end user to the request, token and cost
	// counters. Off by default: every user is a new series.
	UserLabel bool `yaml:"user_label"`
	// Buckets are the latency histogram bounds in seconds.
	Buckets []float64 `yaml:"buckets"`
}

// Metrics defaults.
const (
	DefaultMetricsPath      = "/metrics"
	DefaultMetricsMaxSeries = 10000
	metricsOff              = "off"
)

// DefaultBuckets suit LLM calls: milliseconds for cached or refused
// requests up to minutes for long generations.
var DefaultBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300}

// Enabled reports whether the metrics endpoint should run.
func (m Metrics) Enabled() bool { return m.Listen != "" && m.Listen != metricsOff }

func (m *Metrics) applyDefaults() {
	if m.Path == "" {
		m.Path = DefaultMetricsPath
	}
	if m.MaxSeries == 0 {
		m.MaxSeries = DefaultMetricsMaxSeries
	}
	if len(m.Buckets) == 0 {
		m.Buckets = append([]float64(nil), DefaultBuckets...)
	}
}

func (c *Config) validateMetrics() []error {
	m := c.Metrics
	var errs []error
	if m.Enabled() {
		if err := validateListen(m.Listen); err != nil {
			errs = append(errs, fmt.Errorf("metrics.listen: %w", err))
		} else if m.Listen == c.Server.Listen && !strings.HasSuffix(m.Listen, ":0") { // :0 picks a free port
			errs = append(errs, errors.New("metrics.listen: must differ from server.listen"))
		}
	}
	if !strings.HasPrefix(m.Path, "/") {
		errs = append(errs, fmt.Errorf("metrics.path: %q must start with /", m.Path))
	}
	if m.MaxSeries < 1 {
		errs = append(errs, errors.New("metrics.max_series: must be at least 1"))
	}
	for i, b := range m.Buckets {
		if b <= 0 || (i > 0 && b <= m.Buckets[i-1]) {
			errs = append(errs, errors.New("metrics.buckets: must be positive and strictly increasing"))
			break
		}
	}
	return errs
}
