// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"errors"
	"time"
)

// exited is called once a process is gone. A crash schedules the next
// start with backoff; a purposeful stop doesn't.
func (s *Stdio) exited(p *proc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.p == p {
		s.p = nil
	}
	if s.stopped[p] {
		delete(s.stopped, p)
		return
	}
	s.failedLocked(p.err, time.Since(p.started))
	s.o.Log.Warn("mcp server exited", "server", s.o.Name, "err", p.err, "next_start", time.Until(s.retryAt).Round(time.Second).String())
}

func (s *Stdio) failedLocked(err error, uptime time.Duration) {
	if uptime >= stableUptime {
		s.fails = 0
	}
	s.fails++
	delay := min(restartFirst<<min(s.fails-1, 10), restartMax)
	s.retryAt, s.lastErr = time.Now().Add(delay), err
	s.healthLocked(false, err)
}

// healthLocked tells Health about a change between running and down;
// a start the caller gave up on says nothing about the program.
func (s *Stdio) healthLocked(up bool, err error) {
	if s.down == !up || errors.Is(err, context.Canceled) {
		return
	}
	s.down = !up
	if s.o.Health != nil {
		s.o.Health(up, err)
	}
}

func (s *Stdio) busy(d int) {
	s.mu.Lock()
	s.busyLocked(d)
	s.mu.Unlock()
}

// busyLocked tracks calls in flight and arms the idle stop at zero.
func (s *Stdio) busyLocked(d int) {
	s.active += d
	if s.idle != nil {
		s.idle.Stop()
		s.idle = nil
	}
	if s.active == 0 && s.o.IdleStop > 0 && s.p != nil {
		p := s.p
		s.idle = time.AfterFunc(s.o.IdleStop, func() { s.idleStop(p) })
	}
}

func (s *Stdio) idleStop(p *proc) {
	s.mu.Lock()
	if s.p != p || s.active > 0 {
		s.mu.Unlock()
		return
	}
	s.p, s.stopped[p] = nil, true
	s.mu.Unlock()
	s.o.Log.Info("mcp server stopped after idling", "server", s.o.Name, "idle", s.o.IdleStop.String())
	p.stop()
}

// Close stops the process and refuses further calls.
func (s *Stdio) Close() error {
	s.mu.Lock()
	s.closed = true
	if s.idle != nil {
		s.idle.Stop()
	}
	p := s.p
	s.p = nil
	if p != nil {
		s.stopped[p] = true
	}
	s.mu.Unlock()
	if p != nil {
		p.stop()
	}
	return nil
}
