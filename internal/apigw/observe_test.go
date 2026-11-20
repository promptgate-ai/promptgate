// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"io"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/netguard"
)

// waitLogged waits for n events: the last one is recorded after the
// answer went out.
func (h *harness) waitLogged(n int) []event.Event {
	h.t.Helper()
	for range 200 {
		if ev := h.logged(); len(ev) >= n {
			return ev
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("logged %d events, want %d", len(h.logged()), n)
	return nil
}

func TestEveryRequestIsLogged(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		c.APIs["blocked"] = config.API{URL: "http://127.0.0.1:9", Timeout: config.DefaultAPITimeout,
			MaxRequestBytes: 10, MaxResponseBytes: 10, Query: config.APIQueryKeep}
	})
	h.do("POST", "/api/echo/repos/x?secret=1", h.full, "{}", "X-PromptGate-User", "alice")
	h.do("GET", "/api/echo/x", "", "")
	h.do("GET", "/api/made-up-name/x", h.full, "")
	h.do("GET", "/api/echo/x", h.other, "")
	h.do("GET", "/api/blocked/x", h.full, "")
	ev := h.waitLogged(5)
	ok := ev[0]
	// Windows' clock advances in steps of 0.5 ms or more; a local echo
	// can finish within one, so its timings may read 0 there.
	timed := ok.TTFB > 0 || ok.Duration > 0 || runtime.GOOS == "windows" && ok.TTFB == 0 && ok.Duration == 0
	if ok.Surface != event.SurfaceAPI || ok.Provider != "echo" || ok.Model != "POST" || ok.Route != "/repos/x" ||
		ok.Key != "full" || ok.User != "alice" || ok.Status != 200 || ok.Bytes != 2 || ok.Err != nil || !timed {
		t.Errorf("success = %+v", ok)
	}
	for i, want := range []struct {
		status        int
		provider, key string
		err           string
	}{{401, "echo", "", "unauthorized"}, {404, "", "", "not_found"}, {403, "echo", "narrow", "forbidden"}} {
		e := ev[i+1]
		if e.Status != want.status || e.Provider != want.provider || e.Key != want.key || e.Err == nil || !strings.HasPrefix(e.Err.Error(), want.err) {
			t.Errorf("event %d = %+v, want %+v", i+1, e, want)
		}
	}
	if ev[2].Route != "/made-up-name/x" {
		t.Errorf("unknown API route = %q", ev[2].Route)
	}
	if e := ev[4]; e.Status != 502 || !netguard.IsBlocked(e.Err) {
		t.Errorf("SSRF event = %+v", e)
	}
}

func TestCutAnswerIsLogged(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.MaxResponseBytes = 20
		c.APIs["echo"] = a
	})
	h.setAnswer(func(w http.ResponseWriter, _ *http.Request) {
		for range 5 {
			_, _ = io.WriteString(w, strings.Repeat("b", 10))
			w.(http.Flusher).Flush()
		}
	})
	h.do("GET", "/api/echo/x", h.full, "")
	e := h.waitLogged(1)[0]
	if e.Err == nil || !strings.Contains(e.Err.Error(), "cut off") || e.Bytes > 20 {
		t.Errorf("event = %+v", e)
	}
}

func TestAPILimits(t *testing.T) {
	h := newHarness(t, func(_ *harness, c *config.Config) {
		r, _ := config.ParseRate("2/m")
		c.Limits.APIs = map[string]config.Limit{"echo": {Requests: r}}
	})
	for i := range 2 {
		if r := h.do("GET", "/api/echo/x", h.full, ""); r.status != 200 {
			t.Fatalf("request %d: %d", i, r.status)
		}
	}
	r := h.do("GET", "/api/echo/x", h.other, "") // the bucket is the API's, not the key's: 403 first
	if r.status != 403 {
		t.Errorf("other key: %d", r.status)
	}
	r = h.do("GET", "/api/echo/x", h.full, "")
	if r.status != 429 || r.errType() != errRateLimited || r.header.Get("Retry-After") == "" {
		t.Errorf("third: %d %s %v", r.status, r.body, r.header)
	}
	// A request refused before admission takes no token: "other" is free.
	if r := h.do("GET", "/api/other/x", h.full, ""); r.status != 200 {
		t.Errorf("other API: %d", r.status)
	}
	if n := len(h.received()); n != 3 {
		t.Errorf("the API saw %d requests, want 3", n)
	}
	if e := h.waitLogged(5)[3]; e.Status != 429 {
		t.Errorf("429 event = %+v", e)
	}
}
