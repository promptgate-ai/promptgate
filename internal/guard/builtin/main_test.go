// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"os"
	"testing"
	"time"
)

// realBudget is the production scan budget; tests about it use this,
// all others get room for slow runners and the race detector.
var realBudget = scanBudget

func TestMain(m *testing.M) {
	scanBudget = func(int) time.Duration { return time.Minute }
	os.Exit(m.Run())
}
