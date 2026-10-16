// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package paths

import (
	"errors"
	"testing"
)

func resolver(goos string, env map[string]string) Resolver {
	return Resolver{
		GOOS:   goos,
		Getenv: func(k string) string { return env[k] },
		Home:   func() (string, error) { return "/home/sk", nil },
	}
}

func TestDefaults(t *testing.T) {
	cases := []struct {
		name, goos   string
		env          map[string]string
		config, data string
	}{
		{"linux", "linux", nil, "/home/sk/.config/promptgate/promptgate.yaml", "/home/sk/.local/share/promptgate"},
		{"macos", "darwin", nil, "/home/sk/.config/promptgate/promptgate.yaml", "/home/sk/.local/share/promptgate"},
		{"xdg", "linux", map[string]string{"XDG_CONFIG_HOME": "/cfg", "XDG_DATA_HOME": "/dat"},
			"/cfg/promptgate/promptgate.yaml", "/dat/promptgate"},
		{"xdg relative ignored", "linux", map[string]string{"XDG_CONFIG_HOME": "rel"},
			"/home/sk/.config/promptgate/promptgate.yaml", "/home/sk/.local/share/promptgate"},
		{"windows", "windows", map[string]string{"APPDATA": `C:\Users\sk\AppData\Roaming`, "LOCALAPPDATA": `C:\Users\sk\AppData\Local`},
			`C:\Users\sk\AppData\Roaming\promptgate\promptgate.yaml`, `C:\Users\sk\AppData\Local\promptgate`},
		{"overrides", "linux", map[string]string{EnvConfig: "/etc/pg.yaml", EnvDataDir: "/var/lib/pg"},
			"/etc/pg.yaml", "/var/lib/pg"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := resolver(c.goos, c.env)
			if got, err := r.ConfigFile(); err != nil || got != c.config {
				t.Errorf("ConfigFile = %q, %v; want %q", got, err, c.config)
			}
			if got, err := r.DataDir(); err != nil || got != c.data {
				t.Errorf("DataDir = %q, %v; want %q", got, err, c.data)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	if _, err := resolver("windows", nil).ConfigFile(); err == nil {
		t.Error("windows without APPDATA must fail")
	}
	r := resolver("linux", nil)
	r.Home = func() (string, error) { return "", errors.New("no home") }
	if _, err := r.DataDir(); err == nil {
		t.Error("missing home must fail")
	}
}

func TestDefaultUsesRuntime(t *testing.T) {
	if r := Default(); r.GOOS == "" || r.Getenv == nil || r.Home == nil {
		t.Fatal("Default resolver incomplete")
	}
}
