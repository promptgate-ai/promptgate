// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"time"
)

// Audit configures the audit trail.
type Audit struct {
	// Retention deletes entries older than this, keeping the chain
	// verifiable; 0 (default) keeps them forever.
	Retention Duration `yaml:"retention"`
}

// minAuditRetention keeps a typo ("1h") from wiping the trail.
const minAuditRetention = Duration(24 * time.Hour)

func (a Audit) validate() error {
	if a.Retention != 0 && a.Retention < minAuditRetention {
		return errors.New("audit.retention: must be at least 1d, or 0 to keep entries forever")
	}
	return nil
}
