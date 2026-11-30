// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"sync/atomic"
	"time"
)

// batcher queues items of one signal and hands them to send in batches:
// when a batch is full, at least every flushEvery, and once more on
// close. add never blocks; a full queue drops and counts.
type batcher[T any] struct {
	queue                 chan T
	size                  int
	every                 time.Duration
	send                  func([]T) error
	sent, dropped, failed atomic.Int64
	done                  chan struct{}
}

func newBatcher[T any](queue, size int, every time.Duration, send func([]T) error) *batcher[T] {
	b := &batcher[T]{queue: make(chan T, queue), size: size, every: every, send: send, done: make(chan struct{})}
	go b.loop()
	return b
}

func (b *batcher[T]) add(v T) {
	select {
	case b.queue <- v:
	default:
		b.dropped.Add(1)
	}
}

// close sends what is queued and returns when that is done.
func (b *batcher[T]) close() {
	close(b.queue)
	<-b.done
}

func (b *batcher[T]) stats() Stats {
	return Stats{b.sent.Load(), b.dropped.Load(), b.failed.Load()}
}

func (b *batcher[T]) loop() {
	defer close(b.done)
	batch := make([]T, 0, b.size)
	tick := time.NewTicker(b.every)
	defer tick.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := b.send(batch); err != nil {
			b.failed.Add(int64(len(batch)))
		} else {
			b.sent.Add(int64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case v, ok := <-b.queue:
			if !ok {
				flush()
				return
			}
			if batch = append(batch, v); len(batch) >= b.size {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}
