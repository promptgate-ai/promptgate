// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
)

func TestUIDefaultsAndYAML(t *testing.T) {
	d := Default().UI
	if !d.On() || d.Listen != DefaultUIListen || d.Mount != "" || d.SessionTTL != DefaultUISessionTTL || d.SecureCookies {
		t.Errorf("defaults = %+v", d)
	}
	cfg, _, err := Load(Options{Path: write(t, "ui:\n  enabled: false\n")})
	if err != nil || cfg.UI.On() {
		t.Errorf("enabled: false: %+v %v", cfg.UI, err)
	}
	cfg, _, err = Load(Options{Path: write(t, "ui:\n  mount: /admin\n")})
	if err != nil || cfg.UI.Mount != "/admin" {
		t.Errorf("mount: %+v %v", cfg.UI, err)
	}
}

func TestUIOverride(t *testing.T) {
	path := write(t, "ui:\n  mount: /ui\n")
	cfg, _, err := Load(Options{Path: path, Getenv: env(map[string]string{EnvUI: "0.0.0.0:9000"})})
	if err != nil || cfg.UI.Listen != "0.0.0.0:9000" || cfg.UI.Mount != "" {
		t.Errorf("env listen replaces the mount: %+v %v", cfg.UI, err)
	}
	cfg, _, err = Load(Options{Path: path, Getenv: env(map[string]string{EnvUI: "0.0.0.0:9000"}), Flags: Overrides{UI: "off"}})
	if err != nil || cfg.UI.On() {
		t.Errorf("flag off: %+v %v", cfg.UI, err)
	}
	cfg, _, err = Load(Options{Path: write(t, "ui:\n  enabled: false\n"), Flags: Overrides{UI: "127.0.0.1:9001"}})
	if err != nil || !cfg.UI.On() || cfg.UI.Listen != "127.0.0.1:9001" {
		t.Errorf("a listen flag turns the UI on: %+v %v", cfg.UI, err)
	}
}

func TestUIInvalid(t *testing.T) {
	bad := map[string]string{
		`ui.listen: "nope" is not host:port`: "ui:\n  listen: nope\n",
		"the gateway's own address":          "server:\n  listen: 127.0.0.1:7000\nui:\n  listen: 127.0.0.1:7000\n",
		"without a trailing slash":           "ui:\n  mount: /ui/\n",
		"must be a path like /ui":            "ui:\n  mount: ui\n",
		"may not contain wildcards":          "ui:\n  mount: /u{x}\n",
		"taken by the agent proxy":           "ui:\n  mount: /v1/ui\n",
		"overlaps surfaces.ai_gateway.mount": "ui:\n  mount: /gw/ui\n",
		"between 5m and 7d":                  "ui:\n  session_ttl: 1m\n",
		"must be between 5m":                 "ui:\n  session_ttl: 8d\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", body, err, want)
		}
	}
	// Turned off, its settings don't matter.
	if _, _, err := Load(Options{Path: write(t, "ui:\n  enabled: false\n  listen: nope\n")}); err != nil {
		t.Errorf("disabled UI: %v", err)
	}
	if _, _, err := Load(Options{Path: write(t, "surfaces:\n  ai_gateway:\n    mount: /api\nui:\n  mount: /api/x\n")}); err == nil {
		t.Error("a mount inside the gateway's must fail")
	}
}
