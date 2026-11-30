// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
)

// TestManagementAPIWrites: actions need control: write, go through the
// checked path into the audit trail as api:<key>, refuse stale If-Match,
// and the OpenAPI document lists exactly what the API serves.
func TestManagementAPIWrites(t *testing.T) {
	plain := map[string]string{}
	cfg := "keys:\n"
	for _, k := range []struct{ name, control string }{{"admin", "write"}, {"viewer", "read"}} {
		p, hash, err := auth.Generate()
		if err != nil {
			t.Fatal(err)
		}
		plain[k.name] = p
		cfg += "  - name: " + k.name + "\n    hash: " + hash + "\n    control: " + k.control + "\n"
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, cfg)
	stopped := false
	defer func() {
		if !stopped {
			stop()
		}
	}()
	do := func(who, method, path, body string, hdr ...string) (int, string, http.Header) {
		req, _ := http.NewRequest(method, "http://"+addr+"/control/v1/"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+plain[who])
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b), res.Header
	}

	_, _, hdr := do("admin", "GET", "keys", "")
	etag := hdr.Get("ETag")
	if etag == "" {
		t.Fatal("GET sends no ETag")
	}
	for _, c := range []struct {
		who, path, body string
		status          int
		want            string
	}{
		{"viewer", "key-create", `{"name":"ci"}`, 403, "control: write"},
		{"admin", "stats", `{}`, 405, "read with GET"},
		{"admin", "key-create", `{"name":`, 400, "not valid JSON"},
		{"admin", "key-create", `{"name":"ci","colour":"red"}`, 400, "invalid_request"},
		{"admin", "key-disable", `{"name":"nobody"}`, 404, "no key named"},
		{"admin", "key-disable", `{"name":"admin"}`, 422, "can't revoke itself"},
	} {
		if status, body, _ := do(c.who, "POST", c.path, c.body); status != c.status || !strings.Contains(body, c.want) {
			t.Errorf("%s %s: %d %s", c.who, c.path, status, body)
		}
	}

	status, body, hdr := do("admin", "POST", "key-create", `{"name":"ci","control":"read"}`, "If-Match", etag)
	var created struct{ Name, Key string }
	if status != 200 || json.Unmarshal([]byte(body), &created) != nil || !strings.HasPrefix(created.Key, "pg_") || hdr.Get("ETag") == etag {
		t.Fatalf("key-create: %d %s etag %q", status, body, hdr.Get("ETag"))
	}
	// The new key reads at once; the old version is stale now.
	plain["ci"] = created.Key
	if status, _, _ := do("ci", "GET", "budgets", ""); status != 200 {
		t.Errorf("new key: %d", status)
	}
	if status, body, _ := do("admin", "POST", "key-disable", `{"name":"ci"}`, "If-Match", etag); status != 412 || !strings.Contains(body, "precondition_failed") {
		t.Errorf("stale If-Match: %d %s", status, body)
	}
	if status, body, _ := do("admin", "POST", "key-create", `{"name":"ci"}`); status != 409 || !strings.Contains(body, "already exists") {
		t.Errorf("duplicate: %d %s", status, body)
	}
	if status, _, _ := do("admin", "POST", "key-disable", `{"name":"ci"}`, "If-Match", hdr.Get("ETag")); status != 200 {
		t.Errorf("current If-Match: %d", status)
	}
	// The audit trail through the API: the changes just made, as api:admin.
	if status, body, _ := do("viewer", "GET", "audit?action=key.*&limit=5", ""); status != 200 ||
		!strings.Contains(body, `"action":"key.created"`) || !strings.Contains(body, `"actor":"api:admin"`) {
		t.Errorf("audit: %d %s", status, body)
	}
	status, body, _ = do("viewer", "GET", "openapi.json", "")
	var doc struct {
		OpenAPI string                    `json:"openapi"`
		Paths   map[string]map[string]any `json:"paths"`
	}
	if status != 200 || json.Unmarshal([]byte(body), &doc) != nil || doc.OpenAPI != "3.1.0" ||
		doc.Paths["/stats"]["get"] == nil || doc.Paths["/key-create"]["post"] == nil || doc.Paths["/stats"]["post"] != nil {
		t.Errorf("openapi: %d %.300s", status, body)
	}
	stop()
	stopped = true
	if code := h.run("audit", "list", "--actor", "api:admin", "--json"); code != 0 || !strings.Contains(h.out.String(), `"action":"key.created"`) ||
		!strings.Contains(h.out.String(), `"action":"key.disabled"`) {
		t.Errorf("audit: %s %s", h.out, h.err)
	}

}

// TestManagementAPIIfMatchRace: ten changes sent at once with the same
// If-Match — exactly one gets through, the others see a newer version.
func TestManagementAPIIfMatchRace(t *testing.T) {
	p, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "keys:\n  - name: admin\n    hash: "+hash+"\n    control: write\n")
	defer stop()
	req := func(method, path, body, etag string) (int, http.Header) {
		r, _ := http.NewRequest(method, "http://"+addr+"/control/v1/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+p)
		if etag != "" {
			r.Header.Set("If-Match", etag)
		}
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Error(err)
			return 0, nil
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode, res.Header
	}
	_, hdr := req("GET", "keys", "", "")
	etag := hdr.Get("ETag")
	codes := make(chan int, 10)
	for i := range 10 {
		go func() {
			code, _ := req("POST", "key-create", `{"name":"race-`+strconv.Itoa(i)+`"}`, etag)
			codes <- code
		}()
	}
	got := map[int]int{}
	for range 10 {
		got[<-codes]++
	}
	if got[200] != 1 || got[412] != 9 {
		t.Errorf("status counts %v, want one 200 and nine 412", got)
	}
}
