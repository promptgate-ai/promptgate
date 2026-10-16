// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package cli

import (
	"os"
	"syscall"
)

// reloadSignals are the signals that trigger a config reload.
func reloadSignals() []os.Signal { return []os.Signal{syscall.SIGHUP} }
