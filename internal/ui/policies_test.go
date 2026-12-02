// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
)

func policyHarness(t *testing.T, body string) (*harness, string, func(p string) url.Values, *http.Cookie) {
	t.Helper()
	h := newHarness(t, "")
	_, hash, _ := auth.Generate()
	path := liveConfig(t, h, strings.ReplaceAll(body, "HASH", hash))
	c := h.signIn("admin", testPassword)
	form := func(p string) url.Values {
		_, page := h.do("GET", p, c, nil)
		return url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(page)[1]}, "action": {"save"}}
	}
	return h, path, form, c
}

func TestLimitsForm(t *testing.T) {
	h, path, form, c := policyHarness(t, "keys:\n  - {name: shop, hash: HASH}\nlimits:\n  keys:\n    shop: 60/m   # the shop\n")
	_, page := h.do("GET", "/policies/limits", c, nil)
	if !strings.Contains(page, `value="shop"`) || !strings.Contains(page, `value="60/m"`) {
		t.Fatal("the form shows the entries as written")
	}
	f := form("/policies/limits")
	f["row_scope"], f["row_name"] = []string{"keys", "keys", "endpoints"}, []string{"shop", "*", ""}
	f["row_requests"], f["row_burst"] = []string{"60/m", "10/s", ""}, []string{"", "20", ""}
	if res, _ := h.do("POST", "/policies/limits", c, f); res.Header.Get("Location") != "/policies/limits?done=policy" {
		t.Fatalf("save: %d", res.StatusCode)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "shop: 60/m   # the shop") || !strings.Contains(string(got), `'*': {requests: 10/s, burst: 20}`) {
		t.Errorf("file:\n%s", got)
	}
	if r, ok := h.snap.Limits.Keys.For("other"); !ok || r.Text != "10/s" {
		t.Errorf("the gateway applies * at once: %+v", r)
	}
	for rate, want := range map[string]string{"lots": "invalid rate"} {
		f := form("/policies/limits")
		f["row_scope"], f["row_name"], f["row_requests"], f["row_burst"] = []string{"keys"}, []string{"shop"}, []string{rate}, []string{""}
		if res, body := h.do("POST", "/policies/limits", c, f); res.StatusCode != 422 || !strings.Contains(body, want) {
			t.Errorf("%s: %d", rate, res.StatusCode)
		}
	}
	f = form("/policies/limits")
	f["row_scope"], f["row_name"], f["row_requests"], f["row_burst"] = []string{"endpoints"}, []string{"nope"}, []string{"1/s"}, []string{""}
	if res, body := h.do("POST", "/policies/limits", c, f); res.StatusCode != 422 || !strings.Contains(body, "limits.endpoints.nope") {
		t.Errorf("unknown endpoint: %d", res.StatusCode)
	}
	f = form("/policies/limits") // no rows: the section goes
	if res, _ := h.do("POST", "/policies/limits", c, f); res.StatusCode != 303 {
		t.Fatalf("clear: %d", res.StatusCode)
	}
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "limits") {
		t.Errorf("empty limits remain:\n%s", got)
	}
}

func TestLimitsFormMCP(t *testing.T) {
	h, path, form, c := policyHarness(t, "mcp:\n  servers:\n    docs: {url: \"https://docs.example/mcp\"}\n"+
		"limits:\n  mcp:\n    docs/search: 5/m\nbudgets:\n  total: {daily_usd: 3}\n")
	_, page := h.do("GET", "/policies/limits", c, nil)
	if !strings.Contains(page, "MCP servers and tools") || !strings.Contains(page, `value="docs/search"`) {
		t.Fatal("the limits page has an MCP scope with its entries")
	}
	if _, page := h.do("GET", "/policies/budgets", c, nil); strings.Contains(page, "MCP servers and tools") {
		t.Error("budgets have no MCP scope")
	}
	f := form("/policies/limits")
	f["row_scope"], f["row_name"], f["row_requests"], f["row_burst"] = []string{"mcp", "mcp"}, []string{"docs/search", "*"}, []string{"5/m", "100/m"}, []string{"", ""}
	if res, _ := h.do("POST", "/policies/limits", c, f); res.StatusCode != 303 {
		t.Fatalf("save: %d", res.StatusCode)
	}
	if r, ok := h.snap.Limits.MCP.For("docs"); !ok || r.Text != "100/m" {
		t.Errorf("mcp * = %+v", r)
	}
	// Saving the budgets page leaves limits.mcp alone, and the other way round.
	bf := form("/policies/budgets")
	bf.Set("total_daily_usd", "4")
	if res, _ := h.do("POST", "/policies/budgets", c, bf); res.StatusCode != 303 {
		t.Fatalf("budgets: %d", res.StatusCode)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "docs/search: 5/m") {
		t.Errorf("limits.mcp survives a budgets save:\n%s", got)
	}
	f = form("/policies/limits")
	f["row_scope"], f["row_name"], f["row_requests"], f["row_burst"] = []string{"mcp"}, []string{"ghost"}, []string{"1/s"}, []string{""}
	if res, body := h.do("POST", "/policies/limits", c, f); res.StatusCode != 422 || !strings.Contains(body, "ghost") {
		t.Errorf("unknown server: %d", res.StatusCode)
	}
}

func TestBudgetsForm(t *testing.T) {
	h, path, form, c := policyHarness(t, "keys:\n  - {name: shop, hash: HASH}\n")
	f := form("/policies/budgets")
	f.Set("timezone", "Europe/Berlin")
	f.Set("total_monthly_usd", "500")
	f["row_scope"], f["row_name"], f["row_daily_usd"], f["row_monthly_usd"], f["row_daily_tokens"], f["row_monthly_tokens"] =
		[]string{"keys"}, []string{"*"}, []string{"5"}, []string{""}, []string{"100,000"}, []string{""}
	if res, body := h.do("POST", "/policies/budgets", c, f); res.StatusCode != 303 {
		t.Fatalf("save: %d %s", res.StatusCode, body)
	}
	got, _ := os.ReadFile(path)
	for _, want := range []string{"timezone: Europe/Berlin", "total: {monthly_usd: 500}", `'*': {daily_usd: 5, daily_tokens: 100000}`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if h.snap.Budgets.Total.MonthlyUSD != 500 {
		t.Error("reloaded")
	}
	for field, val := range map[string]string{"timezone": "Mars/Base", "total_daily_usd": "-1"} {
		f := form("/policies/budgets")
		f.Set(field, val)
		if res, _ := h.do("POST", "/policies/budgets", c, f); res.StatusCode != 422 {
			t.Errorf("%s=%s: %d", field, val, res.StatusCode)
		}
	}
	f = form("/policies/budgets")
	f["row_scope"], f["row_name"] = []string{"keys"}, []string{"shop"}
	if res, body := h.do("POST", "/policies/budgets", c, f); res.StatusCode != 422 || !strings.Contains(body, "sets no limit") {
		t.Errorf("empty entry: %d", res.StatusCode)
	}
}

func TestGuardrailsForm(t *testing.T) {
	h, path, form, c := policyHarness(t, "keys:\n  - {name: ci, hash: HASH}\nguardrails:\n  secrets: {action: block}   # always\n  keys:\n    ci: {secrets: {action: log}}\n")
	_, page := h.do("GET", "/policies/guardrails", c, nil)
	if !strings.Contains(page, "secrets: {action: block}") || strings.Contains(page, "ci: {secrets") || !strings.Contains(page, "Key ci") {
		t.Error("global rules shown without the overrides, overrides listed")
	}
	f := form("/policies/guardrails")
	f.Set("scope", "global")
	f.Set("content", "secrets: {action: block}   # always\npii: {action: mask}\n")
	if res, body := h.do("POST", "/policies/guardrails", c, f); res.StatusCode != 303 {
		t.Fatalf("save: %d %s", res.StatusCode, body)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "pii: {action: mask}") || !strings.Contains(string(got), "ci: {secrets: {action: log}}") {
		t.Errorf("global save must keep the overrides:\n%s", got)
	}
	f = form("/policies/guardrails?scope=keys:ci")
	f.Set("scope", "keys:ci")
	f.Set("content", "")
	h.do("POST", "/policies/guardrails", c, f)
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "keys:\n    ci") || strings.Contains(string(got), "  keys:") {
		t.Errorf("an emptied override goes, with its section:\n%s", got)
	}
	for content, want := range map[string]string{"frobnicate: {}": "unknown guardrail", "keys: {}": "own scope", "- a": "guard names"} {
		f := form("/policies/guardrails")
		f.Set("scope", "global")
		f.Set("content", content)
		if res, body := h.do("POST", "/policies/guardrails", c, f); res.StatusCode != 422 || !strings.Contains(body, want) {
			t.Errorf("%q: %d", content, res.StatusCode)
		}
	}
	if res, _ := h.do("GET", "/policies/guardrails?scope=planets:x", c, nil); res.StatusCode != 404 {
		t.Errorf("bad scope: %d", res.StatusCode)
	}
	if _, page := h.do("GET", "/policies/guardrails?kind=endpoints&name=ticket", c, nil); !strings.Contains(page, "Endpoint ticket") {
		t.Error("the picker opens an override")
	}
}

func TestProvidersForm(t *testing.T) {
	h, path, form, c := policyHarness(t, "providers:\n  openai:\n    api_key: sk-inline-secret\n    headers: {X-Team: a}\n  groq:\n    api_key: ${GROQ_KEY}\nmodels:\n  fast: {provider: openai, model: gpt-4.1-mini, system: Be brief.}\n")
	_, page := h.do("GET", "/policies/providers", c, nil)
	if strings.Contains(page, "sk-inline-secret") || !strings.Contains(page, "written into the config file") || !strings.Contains(page, "${GROQ_KEY}") {
		t.Fatal("an inline key is never shown; a reference is")
	}
	f := form("/policies/providers")
	f["row_scope"] = []string{"providers", "providers", "models", "models"}
	f["row_name"] = []string{"openai", "groq", "fast", "smart"}
	f["row_preset"], f["row_base_url"], f["row_timeout"] = []string{"", "", "", ""}, []string{"", "", "", ""}, []string{"", "", "", ""}
	f["row_api_key"] = []string{"", "", "", ""}
	f["row_provider"], f["row_model"] = []string{"", "", "openai", "openai"}, []string{"", "", "gpt-4.1-mini", "gpt-4.1"}
	f["row_fallbacks"] = []string{"", "", "", "fast"}
	if res, body := h.do("POST", "/policies/providers", c, f); res.StatusCode != 303 {
		t.Fatalf("save: %d %s", res.StatusCode, body)
	}
	got, _ := os.ReadFile(path)
	for _, want := range []string{"api_key: sk-inline-secret", "headers: {X-Team: a}", "system: Be brief.", "fallbacks: [fast]"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(string(got), "GROQ_KEY") {
		t.Errorf("an emptied reference is removed:\n%s", got)
	}
	if a, ok := h.snap.Aliases["smart"]; !ok || len(a.Fallbacks) != 1 {
		t.Error("the new alias is live")
	}
}

func TestEffective(t *testing.T) {
	h, _, _, c := policyHarness(t, "keys:\n  - {name: shop, hash: HASH, providers: [anthropic]}\nmodels:\n  fast: {provider: openai, model: mock-1}\n"+
		"limits:\n  keys: {\"*\": 60/m}\n  models: {fast: {requests: 5/s, burst: 9}}\nbudgets:\n  keys: {shop: {daily_usd: 2}}\n"+
		"guardrails:\n  pii: {action: mask}\n  keys:\n    shop: {pii: {action: log}, secrets: {}}\n")
	h.logRequests(request(h.now, "mock-1", "shop", 200, "500"))
	_, body := h.do("GET", "/policies/effective?key=shop&model=fast&user=alice", c, nil)
	for _, want := range []string{"fast → openai:mock-1", "* (every name)", "60/m", "5/s, burst 9", "daily_usd $2.00", "$0.50 (25%)",
		"every request → key shop", "action: log", "may not use openai"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if m := cspViolation.FindString(body); m != "" {
		t.Errorf("%q breaks the CSP", m)
	}
	_, body = h.do("GET", "/policies/effective?key=ghost", c, nil)
	if !strings.Contains(body, "There is no key ghost") {
		t.Error("unknown key")
	}
}

func TestEffectiveMCP(t *testing.T) {
	h, _, _, c := policyHarness(t, "keys:\n  - {name: shop, hash: HASH, mcp: [docs/search], access: {\"*\": read, mcp:docs/search: write}}\n  - {name: ops, hash: HASH, mcp: [other]}\n"+
		"mcp:\n  servers:\n    docs: {url: \"https://docs.example/mcp\"}\n    other: {url: \"https://other.example/mcp\"}\n"+
		"limits:\n  mcp: {\"*\": 100/m, docs/search: 5/m}\n"+
		"guardrails:\n  pii: {action: mask}\n  mcp:\n    docs: {pii: {action: redact}}\n  keys:\n    shop: {secrets: {}}\n")
	_, body := h.do("GET", "/policies/effective?key=shop&mcp=docs", c, nil)
	for _, want := range []string{`<option selected>docs</option>`, "arguments count as assistant, results as tool", "docs/search",
		"100/m", "5/m", "every request → MCP server docs", "action: redact", "No budget applies", "read (single tools may differ)"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if _, body = h.do("GET", "/policies/effective?key=ops&mcp=docs", c, nil); !strings.Contains(body, "may not use docs") {
		t.Error("a key without access to the server")
	}
	if _, body = h.do("GET", "/policies/effective?mcp=ghost", c, nil); !strings.Contains(body, "There is no MCP server ghost") {
		t.Error("unknown server")
	}
}

func TestGuardrailsKeepMCPOverrides(t *testing.T) {
	h, path, form, c := policyHarness(t, "mcp:\n  servers:\n    docs: {url: \"https://docs.example/mcp\"}\n"+
		"guardrails:\n  secrets: {action: block}\n  mcp:\n    docs: {pii: {action: redact}}\n")
	_, page := h.do("GET", "/policies/guardrails", c, nil)
	if strings.Contains(page, "docs: {pii") || !strings.Contains(page, "MCP server docs") {
		t.Error("the MCP override is a scope of its own, not a global rule")
	}
	f := form("/policies/guardrails")
	f.Set("scope", "global")
	f.Set("content", "secrets: {action: log}\n")
	if res, body := h.do("POST", "/policies/guardrails", c, f); res.StatusCode != 303 {
		t.Fatalf("save: %d %s", res.StatusCode, body)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "docs: {pii: {action: redact}}") {
		t.Errorf("global save must keep the MCP overrides:\n%s", got)
	}
	if _, page := h.do("GET", "/policies/guardrails?kind=mcp&name=docs", c, nil); !strings.Contains(page, "pii: {action: redact}") {
		t.Error("the picker opens an MCP override")
	}
}
