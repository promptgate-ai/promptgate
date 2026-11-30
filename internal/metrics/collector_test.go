// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package metrics

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/budget"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

func served(model, key string, status int, body string) event.Event {
	tap := usage.NewTap("application/json")
	_, _ = tap.Write([]byte(body))
	return event.Event{Time: time.Now(), Route: "/v1/messages", Provider: "anthropic", Preset: "anthropic",
		Model: model, Key: key, Status: status, TTFB: 200 * time.Millisecond, Duration: 2 * time.Second, Tap: tap}
}

func newCollector(t *testing.T, o Options) *Collector {
	t.Helper()
	if o.Buckets == nil {
		o.Buckets = config.DefaultBuckets
	}
	if o.MaxSeries == 0 {
		o.MaxSeries = 100
	}
	c := New(o)
	t.Cleanup(c.Close)
	return c
}

func text(t *testing.T, c *Collector) string {
	t.Helper()
	c.Flush()
	var b bytes.Buffer
	if err := c.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func wantLines(t *testing.T, got string, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if !strings.Contains(got, l+"\n") {
			t.Errorf("missing %q in\n%s", l, got)
		}
	}
}

func TestRecordsRequests(t *testing.T) {
	cost := func(e event.Event) (float64, bool) { return float64(e.Usage().Total()) / 1000, e.Model != "free" }
	c := newCollector(t, Options{Cost: cost})
	usageBody := `{"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":5}}`
	c.Observe(served("claude", "ci", 200, usageBody))
	c.Observe(served("claude", "ci", 200, usageBody))
	c.Observe(served("free", "", 200, usageBody))
	refused := event.Event{Route: "/v1/messages", Status: 429, Duration: time.Millisecond, Err: errors.New("rate limit")}
	c.Observe(refused)
	got := text(t, c)
	wantLines(t, got,
		`promptgate_requests_total{route="/v1/messages",provider="anthropic",model="claude",key="ci",status="200"} 2`,
		`promptgate_requests_total{route="/v1/messages",provider="",model="",key="",status="429"} 1`,
		`promptgate_tokens_total{provider="anthropic",model="claude",key="ci",type="input"} 200`,
		`promptgate_tokens_total{provider="anthropic",model="claude",key="ci",type="cache_read"} 10`,
		`promptgate_cost_usd_total{provider="anthropic",model="claude",key="ci"} 0.25`,
		`promptgate_request_duration_seconds_bucket{route="/v1/messages",provider="anthropic",le="2.5"} 3`,
		`promptgate_request_duration_seconds_bucket{route="/v1/messages",provider="anthropic",le="1"} 0`,
		`promptgate_time_to_first_byte_seconds_count{route="/v1/messages",provider="anthropic"} 3`,
	)
	if !strings.Contains(got, `promptgate_build_info{version="`) {
		t.Error("build info missing")
	}
	if strings.Contains(got, `type="cache_write"`) || strings.Contains(got, `model="free",key=""} 0`) {
		t.Errorf("zero values must not create series:\n%s", got)
	}
	if strings.Contains(got, `promptgate_time_to_first_byte_seconds_count{route="/v1/messages",provider=""}`) {
		t.Error("refused requests have no TTFB")
	}
	if strings.Contains(got, "promptgate_spend_usd") {
		t.Error("spend is only exported with a tracker")
	}
}

func TestRecordsGuardFindings(t *testing.T) {
	c := newCollector(t, Options{})
	e := served("m", "", 200, `{}`)
	e.Guard = "secrets: blocked aws_access_key; pii: masked email×3; keywords: logged keyword×2 [pdf]"
	c.Observe(e)
	wantLines(t, text(t, c),
		`promptgate_guardrail_findings_total{guard="secrets",action="blocked",kind="aws_access_key"} 1`,
		`promptgate_guardrail_findings_total{guard="pii",action="masked",kind="email"} 3`,
		`promptgate_guardrail_findings_total{guard="keywords",action="logged",kind="keyword"} 2`,
	)
}

func TestRecordsTokenSaver(t *testing.T) {
	c := newCollector(t, Options{})
	e := served("m", "", 200, `{}`)
	e.Key, e.Guard = "ci", "token_saver: trimmed truncate×2 (47.1 KB); token_saver: logged duplicate (2.0 KB)"
	e.Saved, e.DrySaved = 47_100, 2_000
	c.Observe(e)
	wantLines(t, text(t, c),
		`promptgate_guardrail_findings_total{guard="token_saver",action="trimmed",kind="truncate"} 2`,
		`promptgate_guardrail_findings_total{guard="token_saver",action="logged",kind="duplicate"} 1`,
		`promptgate_token_saver_bytes_total{key="ci",mode="applied"} 47100`,
		`promptgate_token_saver_bytes_total{key="ci",mode="dry_run"} 2000`,
	)
}

func TestRecordsFallbacks(t *testing.T) {
	c := newCollector(t, Options{})
	e := served("gpt", "", 200, `{}`)
	e.Provider, e.Fallback = "openai", "anthropic 529, groq rate-limited, mistral unreachable"
	c.Observe(e)
	wantLines(t, text(t, c),
		`promptgate_fallback_requests_total{route="/v1/messages",provider="openai"} 1`,
		`promptgate_fallback_attempts_total{provider="anthropic",reason="529"} 1`,
		`promptgate_fallback_attempts_total{provider="groq",reason="rate-limited"} 1`,
		`promptgate_fallback_attempts_total{provider="mistral",reason="unreachable"} 1`,
	)
}

func TestSpendGauges(t *testing.T) {
	tr := budget.New(time.UTC, func(event.Event) (float64, bool) { return 0, false })
	defer tr.Close()
	// Mid-month, so the next day is never a new month too.
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	tr.Seed(budget.ScopeKey, "ci", budget.Spend{DayUSD: 1.5, MonthUSD: 4, DayTokens: 10, MonthTokens: 40}, now)
	tr.Seed(budget.ScopeTotal, "", budget.Spend{MonthUSD: 9}, now)
	c := newCollector(t, Options{Budgets: tr})
	c.now = func() time.Time { return now }
	wantLines(t, text(t, c),
		`promptgate_spend_usd{scope="key",name="ci",period="day"} 1.5`,
		`promptgate_spend_usd{scope="key",name="ci",period="month"} 4`,
		`promptgate_spend_tokens{scope="key",name="ci",period="month"} 40`,
		`promptgate_spend_usd{scope="total",name="",period="month"} 9`,
	)
	// User counters are a series each: exported only with the user label.
	tr.Seed(budget.ScopeUser, budget.UserName("shop", "alice"), budget.Spend{DayUSD: 2}, now)
	if got := text(t, c); strings.Contains(got, `scope="user"`) {
		t.Errorf("user spend without user_label:\n%s", got)
	}
	cu := newCollector(t, Options{Budgets: tr, UserLabel: true})
	cu.now = c.now
	wantLines(t, text(t, cu), `promptgate_spend_usd{scope="user",name="shop/alice",period="day"} 2`)
	// The next day the daily gauge drops to zero.
	c.now = func() time.Time { return now.Add(24 * time.Hour) }
	if got := text(t, c); !strings.Contains(got, `{scope="key",name="ci",period="day"} 0`) {
		t.Errorf("day did not roll over:\n%s", got)
	}
}

func TestFullQueueRecordsInline(t *testing.T) {
	// No loop goroutine and an unbuffered queue: Observe must not block.
	reg := newRegistry(10, nil)
	c := &Collector{reg: reg, queue: make(chan event.Event), m: register(reg, []float64{1}, false)}
	c.Observe(served("m", "", 200, `{}`))
	var b bytes.Buffer
	_ = c.WriteTo(&b)
	if !strings.Contains(b.String(), `model="m",key="",status="200"} 1`) {
		t.Errorf("inline record missing:\n%s", b.String())
	}
}

func TestOverflowIsLogged(t *testing.T) {
	var logged bytes.Buffer
	c := newCollector(t, Options{MaxSeries: 1, Log: testLogger(&logged)})
	c.Observe(served("a", "", 200, `{}`))
	c.Observe(served("b", "", 200, `{}`))
	got := text(t, c)
	if !strings.Contains(got, `model="_overflow"`) || !strings.Contains(logged.String(), "promptgate_requests_total") {
		t.Errorf("overflow:\n%s\nlog: %s", got, logged.String())
	}
}

func TestUserLabel(t *testing.T) {
	cost := func(event.Event) (float64, bool) { return 0.5, true }
	usageBody := `{"usage":{"input_tokens":10,"output_tokens":2}}`
	e := served("claude", "shop", 200, usageBody)
	e.User = "alice"
	c := newCollector(t, Options{Cost: cost, UserLabel: true})
	c.Observe(e)
	wantLines(t, text(t, c),
		`promptgate_requests_total{route="/v1/messages",provider="anthropic",model="claude",key="shop",user="alice",status="200"} 1`,
		`promptgate_tokens_total{provider="anthropic",model="claude",key="shop",user="alice",type="input"} 10`,
		`promptgate_cost_usd_total{provider="anthropic",model="claude",key="shop",user="alice"} 0.5`,
	)
	// Off by default: no user label anywhere.
	c = newCollector(t, Options{Cost: cost})
	c.Observe(e)
	if got := text(t, c); strings.Contains(got, "user=") {
		t.Errorf("user label without user_label:\n%s", got)
	}
}

func TestRecordsMCP(t *testing.T) {
	c := newCollector(t, Options{})
	mcp := func(server, tool string, status int) event.Event {
		return event.Event{Time: time.Now(), Route: "tools/call", Provider: server, Model: tool, Key: "agent",
			Status: status, Duration: 30 * time.Millisecond, Surface: event.SurfaceMCP}
	}
	c.Observe(mcp("github", "get_issue", 200))
	c.Observe(mcp("files", "read", 200))
	c.Observe(mcp("files", "read", 502))
	c.Observe(mcp("linear", "x", 429)) // refused before the server: no up sample
	c.Observe(event.Event{Route: "tools/list", Model: "tools/list", Status: 200, Surface: event.SurfaceMCP})
	got := text(t, c)
	for _, want := range []string{
		`promptgate_mcp_requests_total{method="tools/call",server="github",tool="get_issue",key="agent",status="200"} 1`,
		`promptgate_mcp_requests_total{method="tools/list",server="",tool="tools/list",key="",status="200"} 1`,
		`promptgate_mcp_request_duration_seconds_count{method="tools/call",server="files"} 2`,
		`promptgate_mcp_server_up{server="github"} 1`,
		`promptgate_mcp_server_up{server="files"} 0`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(got, `promptgate_mcp_server_up{server="linear"}`) {
		t.Error("a refused request says nothing about the server")
	}
	if strings.Contains(got, `promptgate_requests_total{route="tools/call"`) {
		t.Error("MCP requests must not count as model requests")
	}
}
