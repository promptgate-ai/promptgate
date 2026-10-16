// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package cli

import "os"

// reloadSignals is empty on Windows, which has no SIGHUP; restart the
// service to apply config changes.
func reloadSignals() []os.Signal { return nil }
