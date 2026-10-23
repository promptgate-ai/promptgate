// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
)

func TestStartServesAPIs(t *testing.T) {
	old := watchInterval
	watchInterval = 20 * time.Millisecond
	t.Cleanup(func() { watchInterval = old })
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.Path+" "+r.Header.Get("Authorization"))
	}))
	t.Cleanup(up.Close)
	plain, hash, err := auth.Generate()
	if err != nil {
		t.Fatal(err)
	}
	g := startGatewayEnv(t, map[string]string{"UPSTREAM_TOKEN": "up-secret"}, "keys:\n  - name: ci\n    hash: "+hash+"\napis:\n  echo:\n    url: "+up.URL+"/v3\n    private: true\n"+
		"    headers: { set: { Authorization: \"Bearer ${UPSTREAM_TOKEN}\" } }\n")
	defer func() {
		if err := g.stop(); err != nil {
			t.Errorf("start returned %v", err)
		}
	}()
	if !strings.Contains(g.out.String(), "/api/<api>/… (1 APIs)") {
		t.Errorf("banner lacks the API gateway:\n%s", g.out)
	}
	get := func(path string) (int, string) {
		req, _ := http.NewRequest("GET", "http://"+g.addr+path, nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := get("/api/echo/user/repos"); code != 200 || body != "/v3/user/repos Bearer up-secret" {
		t.Errorf("GET: %d %q", code, body)
	}
	// A reload adds an API without a restart.
	b, _ := os.ReadFile(g.cfgPath)
	if err := os.WriteFile(g.cfgPath, append(b, "  second:\n    url: "+up.URL+"\n    private: true\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { code, _ := get("/api/second/x"); return code == 200 })
}
