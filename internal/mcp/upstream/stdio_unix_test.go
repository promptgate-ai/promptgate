// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package upstream

import (
	"strconv"
	"syscall"
	"testing"
	"time"
)

// A server's own children (npx → node) go with it.
func TestStdioStopsProcessTree(t *testing.T) {
	t.Parallel()
	s, _ := stdioServer(t, "modern")
	pid, err := strconv.Atoi(text(t, stdioCall(t, s, "spawn", "", CallOptions{})))
	if err != nil {
		t.Fatal(err)
	}
	if syscall.Kill(pid, 0) != nil {
		t.Fatal("the child must be running")
	}
	_ = s.Close()
	waitUntil(t, func() bool { return syscall.Kill(pid, 0) != nil })
}

// Servers that ignore a closed stdin get SIGTERM, then SIGKILL.
func TestStdioStopEscalates(t *testing.T) {
	t.Parallel()
	for mode, least := range map[string]time.Duration{"stubborn": 2 * time.Second, "deaf": 4 * time.Second} {
		s, _ := stdioServer(t, mode)
		pid, _ := strconv.Atoi(text(t, stdioCall(t, s, "spawn", "", CallOptions{})))
		start := time.Now()
		_ = s.Close()
		if took := time.Since(start); took < least || took > least+3*time.Second {
			t.Errorf("%s: stop took %s", mode, took)
		}
		waitUntil(t, func() bool { return syscall.Kill(pid, 0) != nil })
	}
}
