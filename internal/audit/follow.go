// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package audit

import (
	"context"
	"time"

	"github.com/promptgate-ai/promptgate/internal/store"
)

// followEvery is how often Follow looks for entries other processes
// (promptgate commands) wrote.
const followEvery = time.Second

// Follow publishes every entry written from now on — by this process or
// another one sharing the database, such as a promptgate command — as
// an event, in order, until ctx ends. The gateway runs it, so changes
// made on the command line reach webhooks too.
func (l *Log) Follow(ctx context.Context) {
	last, err := l.st.LastAuditSeq(ctx)
	if err != nil {
		if ctx.Err() == nil {
			l.o.Log.Error("audit: following the trail failed", "err", err)
		}
		return
	}
	t := time.NewTicker(followEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			last = l.publishAfter(context.WithoutCancel(ctx), last) // written before the stop
			return
		case <-l.poke:
		case <-t.C:
		}
		last = l.publishAfter(ctx, last)
	}
}

func (l *Log) publishAfter(ctx context.Context, last int64) int64 {
	err := l.Each(ctx, store.AuditFilter{AfterSeq: last}, func(r store.AuditRow) error {
		l.publish(r)
		last = r.Seq
		return nil
	})
	if err != nil && ctx.Err() == nil {
		l.o.Log.Error("audit: following the trail failed", "err", err)
	}
	return last
}
