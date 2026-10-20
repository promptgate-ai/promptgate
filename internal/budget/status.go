// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package budget

import (
	"context"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Status reads this day's and month's spend (in budgets.timezone) from
// the request log and lists it against every configured budget; top
// limits the end users shown (0: all).
func Status(ctx context.Context, r *store.Reader, cfg *config.Config, now time.Time, top int) ([]Line, error) {
	b := cfg.Budgets
	if b.IsZero() {
		return nil, nil
	}
	loc, err := b.Location()
	if err != nil {
		return nil, err
	}
	y, m, d := now.In(loc).Date()
	day, month := time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, 1, 0, 0, 0, 0, loc)
	sp, err := r.Spending(ctx, day, month)
	if err != nil {
		return nil, err
	}
	lines := Lines(cfg, sp)
	if len(b.Users) > 0 {
		users, err := r.UserSpending(ctx, day, month, loc)
		if err != nil {
			return nil, err
		}
		lines = append(lines, UserLines(cfg, users, top)...)
	}
	return lines, nil
}

// Share is how much of its limit a line has used: 1 is all of it.
func (l Line) Share() float64 {
	if l.Limit <= 0 {
		return 0
	}
	return l.Used / l.Limit
}
