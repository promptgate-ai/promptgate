// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package event

import (
	"testing"
	"unsafe"
)

// Every sink queues events by value (the request log keeps 65,536), so a
// byte more here is 64 KiB more memory per sink. Rare fields belong in
// Extra.
func TestEventStaysSmall(t *testing.T) {
	if n := unsafe.Sizeof(Event{}); n > 248 {
		t.Errorf("sizeof(Event) = %d bytes; move rarely used fields into Extra", n)
	}
}

func TestExtra(t *testing.T) {
	var e Event
	if e.Extras().Endpoint != "" || e.Extra != nil {
		t.Fatal("no Extra until written")
	}
	e.Ext().Endpoint = "faq"
	e.Ext().CacheHit = true
	if g := e.Extras(); g.Endpoint != "faq" || !g.CacheHit {
		t.Errorf("extras %+v", g)
	}
	if b := Clip(make([]byte, MaxBody+10)); len(b) != MaxBody {
		t.Errorf("clip %d", len(b))
	}
}
