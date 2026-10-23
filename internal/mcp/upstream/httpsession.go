// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"errors"
)

// session returns the current session, connecting once for all callers.
func (c *HTTP) session(ctx context.Context) (*session, error) {
	for {
		c.mu.Lock()
		if s := c.sess; s != nil {
			c.mu.Unlock()
			return s, nil
		}
		if w := c.wait; w != nil {
			c.mu.Unlock()
			select {
			case <-w:
				continue // connected, or failed and we try ourselves
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		w := make(chan struct{})
		c.wait = w
		c.mu.Unlock()
		s, err := c.connect(ctx)
		c.mu.Lock()
		c.wait = nil
		if err == nil {
			c.sess = s
		}
		c.err = err
		c.health(err)
		c.mu.Unlock()
		close(w)
		return s, err
	}
}

func (c *HTTP) reset(s *session) {
	c.mu.Lock()
	if c.sess == s {
		c.sess = nil
	}
	c.mu.Unlock()
}

// health tells Health about a change between reachable and down. A
// cancelled caller or missing credentials say nothing about the server.
// The caller holds c.mu.
func (c *HTTP) health(err error) {
	if err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, ErrUnauthorized)) {
		return
	}
	if c.down == (err != nil) {
		return
	}
	c.down = err != nil
	if c.o.Health != nil {
		c.o.Health(err == nil, err)
	}
}
