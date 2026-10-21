// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix && !linux

package upstream

import "syscall"

// parentDeath: no kernel support outside Linux; a server whose stdin
// closes when PromptGate dies is expected to exit on its own.
func parentDeath(*syscall.SysProcAttr) {}
