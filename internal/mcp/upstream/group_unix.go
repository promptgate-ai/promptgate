// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package upstream

import (
	"os/exec"
	"sync"
	"syscall"
)

// prepare puts the server in its own process group, so stopping it
// reaches what it started too (npx → node) and a Ctrl-C in PromptGate's
// terminal doesn't hit it before PromptGate shuts it down in order.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	parentDeath(cmd.SysProcAttr)
}

// group is a server's process group. After release it signals nothing:
// the id may belong to someone else by then.
type group struct {
	mu   sync.Mutex
	pgid int
}

func newGroup(cmd *exec.Cmd) (*group, error) { return &group{pgid: cmd.Process.Pid}, nil }

func (g *group) signal(sig syscall.Signal) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pgid > 0 {
		_ = syscall.Kill(-g.pgid, sig)
	}
}

// stop asks the whole group to exit (SIGTERM).
func (g *group) stop() { g.signal(syscall.SIGTERM) }

// kill ends the whole group (SIGKILL).
func (g *group) kill() { g.signal(syscall.SIGKILL) }

// release forgets the group.
func (g *group) release() {
	g.mu.Lock()
	g.pgid = 0
	g.mu.Unlock()
}
