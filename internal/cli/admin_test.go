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
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
)

// TestManagementAPIReads: the Management API answers keys with control
// access, in one JSON shape, with typed query parameters and pages.
func TestManagementAPIReads(t *testing.T) {
	plain := map[string]string{}
	cfg := "keys:\n"
	for _, k := range []struct{ name, control string }{{"viewer", "read"}, {"agent", ""}} {
		p, hash, err := auth.Generate()
		if err != nil {
			t.Fatal(err)
		}
		plain[k.name] = p
		cfg += "  - name: " + k.name + "\n    hash: " + hash + "\n"
		if k.control != "" {
			cfg += "    control: " + k.control + "\n"
		}
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, cfg)
	defer stop()
	for range 5 {
		post(t, addr, `{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}`)
	}
	get := func(who, method, path string) (int, map[string]any) {
		req, _ := http.NewRequest(method, "http://"+addr+path, nil)
		if who != "" {
			req.Header.Set("Authorization", "Bearer "+who)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, b)
		}
		return res.StatusCode, v
	}
	errType := func(v map[string]any) string {
		e, _ := v["error"].(map[string]any)
		s, _ := e["type"].(string)
		return s
	}

	for _, c := range []struct {
		who, method, path string
		status            int
		typ               string
	}{
		{"", "GET", "/control/v1/stats", 401, "unauthorized"},
		{"sk-provider-key", "GET", "/control/v1/stats", 401, "unauthorized"},
		{plain["agent"], "GET", "/control/v1/stats", 403, "forbidden"},
		{plain["viewer"], "GET", "/control/v1/nothing", 404, "not_found"},
		{plain["viewer"], "GET", "/control/v1/key-create", 405, "method_not_allowed"}, // an action, not a resource
		{plain["viewer"], "GET", "/control/v2/stats", 404, "not_found"},
		{plain["viewer"], "POST", "/control/v1/stats", 405, "method_not_allowed"},
		{plain["viewer"], "GET", "/control/v1/stats?since=soon", 400, "invalid_request"},
		{plain["viewer"], "GET", "/control/v1/logs?limit=many", 400, "invalid_request"},
		{plain["viewer"], "GET", "/control/v1/logs?status=7xx", 400, "invalid_request"},
		{plain["viewer"], "GET", "/control/v1/logs?colour=red", 400, "invalid_request"},
	} {
		if status, v := get(c.who, c.method, c.path); status != c.status || errType(v) != c.typ {
			t.Errorf("%s %s as %.10s: %d %v", c.method, c.path, c.who, status, v)
		}
	}

	status, idx := get(plain["viewer"], "GET", "/control/v1")
	if body, _ := json.Marshal(idx["resources"]); status != 200 || !strings.Contains(string(body), `"path":"/control/v1/oauth-connections"`) ||
		strings.Contains(string(body), "key-create") {
		t.Errorf("index: %d %s", status, body)
	}
	if status, v := get(plain["viewer"], "GET", "/control/v1/stats?since=1h"); status != 200 || v["rows"] == nil {
		t.Errorf("stats: %d %v", status, v)
	}
	if status, v := get(plain["viewer"], "GET", "/control/v1/keys"); status != 200 || strings.Contains(toJSON(v), plain["viewer"]) {
		t.Errorf("keys never carry secrets: %d %v", status, v)
	}

	// The writer stores in batches: wait for the five requests.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, v := get(plain["viewer"], "GET", "/control/v1/logs"); len(v["requests"].([]any)) == 5 || time.Now().After(deadline) {
			break
		}
	}
	// Pages: two, two, one — following next_before.
	var ids []float64
	path := "/control/v1/logs?limit=2"
	for range 4 {
		status, v := get(plain["viewer"], "GET", path)
		if status != 200 {
			t.Fatalf("logs page: %d %v", status, v)
		}
		for _, r := range v["requests"].([]any) {
			ids = append(ids, r.(map[string]any)["id"].(float64))
		}
		next, ok := v["next_before"].(float64)
		if !ok {
			break
		}
		path = "/control/v1/logs?limit=2&before=" + strconv.FormatFloat(next, 'f', 0, 64)
	}
	if len(ids) != 5 || ids[0] != 5 || ids[4] != 1 {
		t.Errorf("paged ids: %v", ids)
	}
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestManagementAPIWithoutLog: resources that read the request log say
// why they can't answer when logging.store is off; the others answer.
func TestManagementAPIWithoutLog(t *testing.T) {
	p, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, "logging:\n  store: off\nkeys:\n  - name: viewer\n    hash: "+hash+"\n    control: read\n")
	defer stop()
	for path, want := range map[string]int{"/control/v1/logs": 409, "/control/v1/config": 200} {
		req, _ := http.NewRequest("GET", "http://"+addr+path, nil)
		req.Header.Set("Authorization", "Bearer "+p)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != want || want == 409 && !strings.Contains(string(b), "logging.store") {
			t.Errorf("%s: %d %s", path, res.StatusCode, b)
		}
	}
}
