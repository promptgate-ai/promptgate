// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "promptgate.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestMissingFileYieldsDefaults(t *testing.T) {
	cfg, src, err := Load(Options{Path: filepath.Join(t.TempDir(), "none.yaml"), Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if src.Loaded || cfg.Server.Listen != DefaultListen || cfg.DefaultProvider != "openai" || cfg.Auth.Mode != AuthAuto {
		t.Fatalf("unexpected defaults: %+v %+v", cfg, src)
	}
	if cfg.Logging.Retention.Std() != 7*24*time.Hour {
		t.Errorf("retention = %v", cfg.Logging.Retention)
	}
}

func TestExplicitMissingFileFails(t *testing.T) {
	if _, _, err := Load(Options{Path: "/does/not/exist.yaml", Explicit: true, Getenv: env(nil)}); err == nil {
		t.Fatal("explicit --config must exist")
	}
}

func TestPrecedenceFlagEnvFileDefault(t *testing.T) {
	path := write(t, "server:\n  listen: 127.0.0.1:1000\ndefault_provider: anthropic\nauth:\n  mode: keys\n")
	cases := []struct {
		name         string
		env          map[string]string
		flags        Overrides
		listen, prov string
		mode         AuthMode
	}{
		{"file", nil, Overrides{}, "127.0.0.1:1000", "anthropic", AuthKeys},
		{"env beats file", map[string]string{EnvListen: "127.0.0.1:2000", EnvProvider: "groq", EnvAuthMode: "passthrough"},
			Overrides{}, "127.0.0.1:2000", "groq", AuthPassthrough},
		{"flag beats env", map[string]string{EnvListen: "127.0.0.1:2000", EnvProvider: "groq"},
			Overrides{Listen: "0.0.0.0:3000", Provider: "mistral", AuthMode: "auto"}, "0.0.0.0:3000", "mistral", AuthAuto},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, src, err := Load(Options{Path: path, Getenv: env(c.env), Flags: c.flags})
			if err != nil {
				t.Fatal(err)
			}
			if !src.Loaded || cfg.Server.Listen != c.listen || cfg.DefaultProvider != c.prov || cfg.Auth.Mode != c.mode {
				t.Errorf("got listen=%s provider=%s mode=%s", cfg.Server.Listen, cfg.DefaultProvider, cfg.Auth.Mode)
			}
		})
	}
}

func TestEnvExpansion(t *testing.T) {
	path := write(t, `providers:
  openai:
    api_key: ${OPENAI_API_KEY}
    headers:
      x-team: "${TEAM:-core}"
      x-cost: "$$5"
  local:
    type: openai-compatible
    base_url: http://${HOST:-localhost}:11434/v1
logging:
  retention: ${RETENTION}
`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(map[string]string{"OPENAI_API_KEY": "sk-test", "RETENTION": "30d"})})
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.Providers["openai"]
	if o.APIKey != "sk-test" || o.Headers["x-team"] != "core" || o.Headers["x-cost"] != "$5" {
		t.Errorf("openai = %+v", o)
	}
	if got := cfg.Providers["local"].BaseURL; got != "http://localhost:11434/v1" {
		t.Errorf("base_url = %q", got)
	}
	if cfg.Logging.Retention.Std() != 30*24*time.Hour || o.Timeout != DefaultProviderTimeout {
		t.Errorf("retention=%v timeout=%v", cfg.Logging.Retention, o.Timeout)
	}
}

func TestValueCannotInjectYAML(t *testing.T) {
	path := write(t, "providers:\n  openai:\n    api_key: ${EVIL}\n")
	cfg, _, err := Load(Options{Path: path, Getenv: env(map[string]string{"EVIL": "x\nserver:\n  listen: 0.0.0.0:1"})})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Listen != DefaultListen || !strings.HasPrefix(cfg.Providers["openai"].APIKey, "x\nserver") {
		t.Fatalf("env value leaked into structure: %+v", cfg.Server)
	}
}

func TestStrictAndInvalid(t *testing.T) {
	bad := map[string]string{
		"unknown key":      "servr:\n  listen: x\n",
		"bad yaml":         "server: [\n",
		"bad duration":     "logging:\n  retention: soon\n",
		"bad listen":       "server:\n  listen: nope\n",
		"bad port":         "server:\n  listen: 127.0.0.1:99999\n",
		"bad mode":         "auth:\n  mode: open\n",
		"bad version":      "version: 2\n",
		"bad type":         "providers:\n  x:\n    type: soap\n",
		"bad base_url":     "providers:\n  x:\n    base_url: ftp://x\n",
		"negative timeout": "providers:\n  x:\n    timeout: -1s\n",
		"bad var":          "providers:\n  x:\n    api_key: ${1BAD}\n",
		"unterminated var": "providers:\n  x:\n    api_key: ${OPEN\n",
	}
	for name, body := range bad {
		t.Run(name, func(t *testing.T) {
			if _, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)}); err == nil {
				t.Errorf("expected error for %q", body)
			}
		})
	}
}

func TestEmptyFileIsDefaults(t *testing.T) {
	cfg, src, err := Load(Options{Path: write(t, "# nothing yet\n"), Getenv: env(nil)})
	if err != nil || !src.Loaded || cfg.Server.Listen != DefaultListen {
		t.Fatalf("cfg=%+v src=%+v err=%v", cfg, src, err)
	}
}

func TestDuration(t *testing.T) {
	for in, want := range map[string]string{"7d": "7d", "90s": "1m30s", "250ms": "250ms", "48h": "2d"} {
		d, err := ParseDuration(in)
		if err != nil || d.String() != want {
			t.Errorf("ParseDuration(%q) = %v, %v; want %s", in, d, err, want)
		}
		if v, _ := d.MarshalYAML(); v != want {
			t.Errorf("MarshalYAML(%q) = %v", in, v)
		}
	}
	for _, in := range []string{"xd", "-1d", "soon"} {
		if _, err := ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q) should fail", in)
		}
	}
}

func TestDefaultIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatal(err)
	}
}
