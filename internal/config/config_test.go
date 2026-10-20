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

func TestKeysInlineAndFile(t *testing.T) {
	h1 := "sha256:" + strings.Repeat("a", 64)
	h2 := "sha256:" + strings.Repeat("b", 64)
	path := write(t, "keys:\n  - name: ci\n    hash: "+h1+"\n    providers: [openai]\n")
	keysPath := filepath.Join(filepath.Dir(path), "keys.yaml")
	if err := SaveKeysFile(keysPath, []Key{{Name: "laptop", Hash: h2}}); err != nil {
		t.Fatal(err)
	}
	cfg, src, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if src.KeysPath != keysPath || len(cfg.Keys) != 2 || cfg.Keys[0].Providers[0] != "openai" || cfg.Keys[1].Name != "laptop" {
		t.Fatalf("keys = %+v (path %s)", cfg.Keys, src.KeysPath)
	}
	if cfg.Server.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Errorf("max body = %d", cfg.Server.MaxBodyBytes)
	}
}

func TestKeysPathResolution(t *testing.T) {
	c := Default()
	if got := c.KeysPath("/etc/pg/promptgate.yaml"); got != filepath.Join("/etc/pg", "keys.yaml") {
		t.Errorf("default = %s", got)
	}
	c.Auth.KeysFile = "secrets/k.yaml"
	if got := c.KeysPath("/etc/pg/promptgate.yaml"); got != filepath.Join("/etc/pg", "secrets", "k.yaml") {
		t.Errorf("relative = %s", got)
	}
	abs := filepath.Join(t.TempDir(), "k.yaml")
	c.Auth.KeysFile = abs
	if got := c.KeysPath("/etc/pg/promptgate.yaml"); got != abs {
		t.Errorf("absolute = %s", got)
	}
}

func TestKeyValidationAndBadKeysFile(t *testing.T) {
	good := "sha256:" + strings.Repeat("c", 64)
	bad := map[string]string{
		"no name":   "keys:\n  - hash: " + good + "\n",
		"duplicate": "keys:\n  - {name: a, hash: " + good + "}\n  - {name: a, hash: " + good + "}\n",
		"bad hash":  "keys:\n  - {name: a, hash: md5:abc}\n",
		"not hex":   "keys:\n  - {name: a, hash: sha256:" + strings.Repeat("z", 64) + "}\n",
		"tiny body": "server:\n  max_body_bytes: 10\n",
		"bad proxy": "server:\n  trusted_proxies: [office]\n",
		"console":   "logging:\n  console: loud\n",
		"price key": "pricing:\n  gpt: {input: 1}\n",
		"price neg": "pricing:\n  openai/gpt: {input: -1}\n",
	}
	for name, body := range bad {
		if _, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)}); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	path := write(t, "")
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "keys.yaml"), []byte("keys: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(Options{Path: path, Getenv: env(nil)}); err == nil {
		t.Error("broken keys file must fail")
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "keys.yaml"), []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(Options{Path: path, Getenv: env(nil)}); err != nil {
		t.Errorf("empty keys file: %v", err)
	}
}

func TestSaveKeysFileErrors(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SaveKeysFile(filepath.Join(blocker, "sub", "keys.yaml"), nil); err == nil {
		t.Error("parent is a file: expected error")
	}
	dir := t.TempDir()
	if _, err := LoadKeysFile(dir); err == nil {
		t.Error("reading a directory must fail")
	}
}

func TestConsoleModePrecedence(t *testing.T) {
	path := write(t, "logging:\n  console: on\n")
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil || cfg.Logging.Console != ConsoleOn {
		t.Fatalf("file: %v %v", cfg.Logging.Console, err)
	}
	cfg, _, err = Load(Options{Path: path, Getenv: env(map[string]string{EnvConsole: "off"})})
	if err != nil || cfg.Logging.Console != ConsoleOff {
		t.Fatalf("env: %v %v", cfg.Logging.Console, err)
	}
	cfg, _, _ = Load(Options{Path: path, Getenv: env(nil), Flags: Overrides{Console: "auto"}})
	if cfg.Logging.Console != ConsoleAuto || Default().Logging.Console != ConsoleAuto {
		t.Errorf("flag/default: %v", cfg.Logging.Console)
	}
}

func TestLoadRaw(t *testing.T) {
	path := write(t, "server:\n  listen: 127.0.0.1:1\n")
	cfg, _, err := Load(Options{Path: path, Files: Overlay{path: []byte("server:\n  listen: 127.0.0.1:2\n")}})
	if err != nil || cfg.Server.Listen != "127.0.0.1:2" {
		t.Errorf("raw must replace the file: %v %v", cfg, err)
	}
	if _, _, err := Load(Options{Path: path, Files: Overlay{path: []byte("nope: 1\n")}}); err == nil {
		t.Error("raw is validated")
	}
	cfg, _, err = Load(Options{Path: path, Files: Overlay{path: []byte{}}})
	if err != nil || cfg.Server.Listen != DefaultListen {
		t.Errorf("an empty raw file is defaults: %v", err)
	}
}

func TestKeysFileOverlay(t *testing.T) {
	path := write(t, "version: 1\n")
	keysPath := filepath.Join(filepath.Dir(path), "keys.yaml")
	raw, err := KeysFileBytes([]Key{{Name: "app", Hash: "sha256:" + strings.Repeat("ab", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(Options{Path: path, Files: Overlay{keysPath: raw}})
	if err != nil || len(cfg.Keys) != 1 || cfg.Keys[0].Name != "app" {
		t.Fatalf("%v %v", cfg, err)
	}
	if keys, err := ParseKeysFile(raw); err != nil || len(keys) != 1 {
		t.Errorf("parse: %v %v", keys, err)
	}
	if _, err := ParseKeysFile([]byte("keys: [{name: a, nope: 1}]\n")); err == nil {
		t.Error("unknown fields are refused")
	}
	if _, _, err := Load(Options{Path: path, Files: Overlay{keysPath: []byte("keys: [{name: x, hash: nope}]\n")}}); err == nil {
		t.Error("an overlaid keys file is validated")
	}
}
