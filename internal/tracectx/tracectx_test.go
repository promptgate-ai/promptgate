// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package tracectx

import (
	"net/http"
	"strings"
	"testing"
)

func TestStart(t *testing.T) {
	h := http.Header{}
	h.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	h.Set("tracestate", "congo=t61rcWkgMzE")
	c := Start(h, 0)
	if !c.Sampled || c.State != "congo=t61rcWkgMzE" || c.Parent == ([8]byte{}) || c.Span == c.Parent {
		t.Fatalf("%+v", c)
	}
	up := c.Header(c.Span)
	if !strings.HasPrefix(up, "00-4bf92f3577b34da6a3ce929d0e0e4736-") || !strings.HasSuffix(up, "-01") || strings.Contains(up, "00f067aa0ba902b7") {
		t.Errorf("upstream traceparent %s", up)
	}
	h.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00")
	if Start(h, 1).Sampled {
		t.Error("the caller's no-sample wins over sample 1")
	}
	for _, bad := range []string{"", "garbage", "00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01", "00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
		"ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-x"} {
		h.Set("traceparent", bad)
		if c := Start(h, 1); c.Parent != ([8]byte{}) || c.Trace == ([16]byte{}) || !c.Sampled {
			t.Errorf("%q: %+v", bad, c)
		}
	}
	h.Set("traceparent", "01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01-future")
	if c := Start(h, 0); c.Parent == ([8]byte{}) {
		t.Error("a later version is read by its first fields")
	}
	if c := Start(http.Header{}, 0); c.Sampled {
		t.Error("sample 0")
	}
}
