// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"testing"
	"time"
)

func TestThrottleWindow(t *testing.T) {
	now := time.Now()
	th := newThrottle(func() time.Time { return now })
	for range 3 {
		th.fail("k")
	}
	if b, _ := th.blocked("k", 3); !b {
		t.Fatal("3 of 3 must block")
	}
	if b, _ := th.blocked("k", 4); b {
		t.Fatal("3 of 4 must not block")
	}
	now = now.Add(failWindow + time.Second)
	if b, _ := th.blocked("k", 3); b {
		t.Error("a new window starts fresh")
	}
	th.fail("k")
	th.clear("k")
	if b, _ := th.blocked("k", 1); b {
		t.Error("clear forgets")
	}
}

func TestThrottleStaysBounded(t *testing.T) {
	now := time.Now()
	th := newThrottle(func() time.Time { return now })
	for i := range maxTracked + 500 {
		th.fail(fmt.Sprint("ip:", i))
	}
	if n := len(th.hits); n > maxTracked {
		t.Errorf("%d windows tracked", n)
	}
	// Old windows go first.
	now = now.Add(failWindow / 2)
	for i := range maxTracked {
		th.fail(fmt.Sprint("new:", i))
	}
	if n := len(th.hits); n > maxTracked {
		t.Errorf("%d windows tracked", n)
	}
}
