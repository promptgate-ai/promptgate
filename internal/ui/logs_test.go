// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/identity"
)

var rowIDRe = regexp.MustCompile(`<tr data-id="(\d+)">`)

func TestLogsList(t *testing.T) {
	h := newHarness(t, "")
	var evs []event.Event
	for i := range pageSize + 5 {
		e := request(h.now.Add(-time.Duration(pageSize+5-i)*time.Second), "gpt-a", "shop", 200, "10")
		if i%10 == 0 {
			e.Status, e.Model = 503, "gpt-b"
		}
		evs = append(evs, e)
	}
	h.logRequests(evs...)
	c := h.signIn("admin", testPassword)
	res, body := h.do("GET", "/logs", c, nil)
	if res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}
	ids := rowIDRe.FindAllStringSubmatch(body, -1)
	if len(ids) != pageSize {
		t.Fatalf("%d rows on the first page", len(ids))
	}
	for _, want := range []string{"gpt-a", "shop", "Older requests", `data-live="/logs/stream?after=` + ids[0][1] + `"`,
		`class="nav-item active"`, "logging.bodies: true"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	older := regexp.MustCompile(`href="(/logs\?before=\d+)"`).FindStringSubmatch(body)
	if older == nil {
		t.Fatal("no link to older requests")
	}
	_, body = h.do("GET", older[1], c, nil)
	if n := len(rowIDRe.FindAllString(body, -1)); n != 5 || strings.Contains(body, "data-live") {
		t.Errorf("second page: %d rows, live=%v", n, strings.Contains(body, "data-live"))
	}

	_, body = h.do("GET", "/logs?status=5xx&model=gpt-b&since=all", c, nil)
	if n := len(rowIDRe.FindAllString(body, -1)); n != 11 || strings.Contains(body, ">gpt-a<") {
		t.Errorf("5xx filter: %d rows", n)
	}
	if !strings.Contains(body, `value="gpt-b"`) || !strings.Contains(body, `<option value="all" selected>`) {
		t.Error("the form must keep the filter")
	}
	res, body = h.do("GET", "/logs?status=teapot", c, nil)
	if res.StatusCode != 200 || !strings.Contains(body, "invalid status filter") || rowIDRe.MatchString(body) {
		t.Errorf("bad filter: %d", res.StatusCode)
	}
	if m := cspViolation.FindString(body); m != "" {
		t.Errorf("%q breaks the CSP", m)
	}
}

func TestLogsMCPRows(t *testing.T) {
	h := newHarness(t, "")
	model := request(h.now.Add(-2*time.Second), "gpt-a", "shop", 200, "10")
	tool := event.Event{Time: h.now.Add(-time.Second), Route: "tools/call", Provider: "github", Model: "get_issue",
		Key: "shop", Status: 200, Duration: time.Millisecond, Surface: event.SurfaceMCP}
	h.logRequests(model, tool)
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/logs?surface=mcp", c, nil)
	if n := len(rowIDRe.FindAllString(body, -1)); n != 1 || !strings.Contains(body, "get_issue") || !strings.Contains(body, ">MCP<") ||
		strings.Contains(body, "gpt-a") {
		t.Errorf("surface=mcp: %d rows\n%s", n, body)
	}
	if !strings.Contains(body, `<option value="mcp" selected>MCP tool calls</option>`) {
		t.Error("the form keeps the surface")
	}
	if _, body = h.do("GET", "/logs?surface=web", c, nil); !strings.Contains(body, "invalid surface") {
		t.Error("an unknown surface is reported")
	}
}

func TestLogsHashedUserFilter(t *testing.T) {
	h := newHarness(t, "")
	cfg := config.Default()
	cfg.Users.Log, cfg.Users.HashKey = "hashed", "0123456789abcdef0123"
	h.setConfig(cfg)
	e := request(h.now, "gpt-a", "shop", 200, "1")
	e.User = h.snap.Users.Logged(identity.User{ID: "alice"})
	h.logRequests(e, request(h.now, "gpt-a", "shop", 200, "1"))
	c := h.signIn("admin", testPassword)
	for _, q := range []string{"alice", e.User} {
		if _, body := h.do("GET", "/logs?user="+q, c, nil); len(rowIDRe.FindAllString(body, -1)) != 1 {
			t.Errorf("user %q: want the one request", q)
		}
	}
}

func TestLogDetail(t *testing.T) {
	h := newHarness(t, "")
	e := request(h.now, "gpt-a", "shop", 200, "10")
	x := e.Ext()
	x.Endpoint, x.EndpointVersion, x.Session = "ticket", "abc123", "s_1"
	x.RequestBody, x.ResponseBody = []byte(`{"model":"gpt-a","messages":[]}`), []byte("data: {\"x\":1}\n\n")
	e.Guard = "pii: masked email×1"
	h.logRequests(e)
	c := h.signIn("admin", testPassword)
	_, list := h.do("GET", "/logs", c, nil)
	id := rowIDRe.FindStringSubmatch(list)[1]
	res, body := h.do("GET", "/logs/"+id, c, nil)
	if res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}
	for _, want := range []string{"Request " + id, "ticket · version abc123", "s_1", "pii: masked email×1",
		"&#34;model&#34;: &#34;gpt-a&#34;", // indented JSON
		"data: {&#34;x&#34;:1}", "Same session", "/logs?since=all&amp;session=s_1", `data-panel="body:response" hidden`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if m := cspViolation.FindString(body); m != "" {
		t.Errorf("%q breaks the CSP", m)
	}
	for _, p := range []string{"/logs/999999", "/logs/abc", "/logs/0"} {
		if res, _ := h.do("GET", p, c, nil); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
}

func TestLogStream(t *testing.T) {
	done := make(chan struct{})
	h := newHarness(t, "")
	h.u.opts.Done = done
	h.now = time.Now()
	h.logRequests(request(h.now, "gpt-a", "shop", 200, "1"))
	c := h.signIn("admin", testPassword)
	_, list := h.do("GET", "/logs?model=gpt-b", c, nil)
	stream := regexp.MustCompile(`data-live="([^"]+)"`).FindStringSubmatch(list)[1]
	if !strings.Contains(stream, "model=gpt-b") {
		t.Fatalf("the stream must carry the filter: %s", stream)
	}
	srv := httptest.NewServer(h.u)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+strings.ReplaceAll(stream, "&amp;", "&"), nil)
	req.AddCookie(c)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("type %q", res.Header.Get("Content-Type"))
	}
	h.logRequests(request(h.now, "gpt-a", "shop", 200, "1"), request(h.now, "gpt-b", "shop", 200, "1"))
	sc := bufio.NewScanner(res.Body)
	var got []string
	deadline := time.After(5 * time.Second)
	lines := make(chan string)
	go func() {
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	for len(got) == 0 || !strings.HasPrefix(got[len(got)-1], "data: </tr>") {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatalf("stream ended: %v", got)
			}
			got = append(got, l)
		case <-deadline:
			t.Fatalf("no row in time: %v", got)
		}
	}
	all := strings.Join(got, "\n")
	if !strings.Contains(all, "event: row") || !strings.Contains(all, "gpt-b") || strings.Contains(all, ">gpt-a<") {
		t.Errorf("stream:\n%s", all)
	}
	close(done) // shutdown ends the stream
	for range lines {
	}
}

func TestLogStreamLimits(t *testing.T) {
	h := newHarness(t, "")
	c := h.signIn("admin", testPassword)
	for range maxStreams {
		h.u.streams <- struct{}{}
	}
	if res, _ := h.do("GET", "/logs/stream", c, nil); res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("too many streams: %d", res.StatusCode)
	}
	for range maxStreams {
		<-h.u.streams
	}
	if res, _ := h.do("GET", "/logs/stream?status=nope", c, nil); res.StatusCode != http.StatusBadRequest {
		t.Errorf("bad filter: %d", res.StatusCode)
	}
	if res, _ := h.do("GET", "/logs/stream", nil, nil); res.StatusCode != http.StatusSeeOther {
		t.Errorf("signed out: %d", res.StatusCode)
	}
}

func TestLogStreamSkipsAhead(t *testing.T) {
	h := newHarness(t, "")
	h.now = time.Now()
	h.logRequests(request(h.now, "gpt-a", "shop", 200, "1"))
	c := h.signIn("admin", testPassword)
	_, list := h.do("GET", "/logs", c, nil)
	after := rowIDRe.FindStringSubmatch(list)[1]
	var evs []event.Event
	for range streamBatch + 50 {
		evs = append(evs, request(h.now, "gpt-b", "shop", 200, "1"))
	}
	h.logRequests(evs...)
	srv := httptest.NewServer(h.u)
	defer srv.Close()
	req, _ := http.NewRequest("GET", srv.URL+"/logs/stream?after="+after, nil)
	req.AddCookie(c)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	var ids []string
	skipped := false
	deadline := time.Now().Add(5 * time.Second)
	for len(ids) < streamBatch && time.Now().Before(deadline) && sc.Scan() {
		switch l := sc.Text(); {
		case l == "event: skip":
			skipped = true
		case strings.HasPrefix(l, "id: "):
			ids = append(ids, l[4:])
		}
	}
	if !skipped || len(ids) != streamBatch {
		t.Fatalf("skip=%v ids=%d", skipped, len(ids))
	}
	first, _ := strconv.Atoi(ids[0])
	last, _ := strconv.Atoi(ids[len(ids)-1])
	a, _ := strconv.Atoi(after)
	if last != a+streamBatch+50 || first != last-streamBatch+1 {
		t.Errorf("the newest rows, oldest first: %d…%d (after %d)", first, last, a)
	}
}
