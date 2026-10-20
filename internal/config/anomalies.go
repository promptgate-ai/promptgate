// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import "errors"

// Anomalies configures the detector that compares each AI Gateway
// endpoint's last five minutes with its past week.
type Anomalies struct {
	// Enabled turns detection on (default) or off; it needs the request
	// log.
	Enabled *bool `yaml:"enabled"`
	// Sensitivity is how many scaled MADs above the median count as an
	// anomaly (default 3.5); higher is calmer.
	Sensitivity float64 `yaml:"sensitivity"`
	// MinRequests a window needs to be judged (default 5).
	MinRequests int64 `yaml:"min_requests"`
}

// On reports whether detection runs.
func (a Anomalies) On() bool { return a.Enabled == nil || *a.Enabled }

func (a *Anomalies) applyDefaults() {
	if a.Sensitivity == 0 {
		a.Sensitivity = 3.5
	}
	if a.MinRequests == 0 {
		a.MinRequests = 5
	}
}

func (a Anomalies) validate() error {
	if a.Sensitivity < 1 || a.MinRequests < 1 {
		return errors.New("anomalies: sensitivity and min_requests must be at least 1")
	}
	return nil
}
