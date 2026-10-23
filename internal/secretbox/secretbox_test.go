// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package secretbox

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func noEnv(string) string { return "" }

func TestSealOpen(t *testing.T) {
	b, err := Load(t.TempDir(), noEnv)
	if err != nil {
		t.Fatal(err)
	}
	s1, s2 := b.Seal([]byte("gho_token"), "oauth:github:access"), b.Seal([]byte("gho_token"), "oauth:github:access")
	if bytes.Equal(s1, s2) || bytes.Contains(s1, []byte("gho_token")) {
		t.Error("each seal uses a fresh nonce and hides the value")
	}
	if got, err := b.Open(s1, "oauth:github:access"); err != nil || string(got) != "gho_token" {
		t.Fatalf("open = %q %v", got, err)
	}
	if _, err := b.Open(s1, "oauth:jira:access"); !errors.Is(err, ErrCorrupt) {
		t.Errorf("another context: %v", err)
	}
	s1[len(s1)-1] ^= 1
	if _, err := b.Open(s1, "oauth:github:access"); !errors.Is(err, ErrCorrupt) {
		t.Errorf("tampered: %v", err)
	}
	if _, err := b.Open([]byte{1, 2}, ""); !errors.Is(err, ErrCorrupt) {
		t.Errorf("short: %v", err)
	}
	other, _ := Load(t.TempDir(), noEnv)
	if _, err := other.Open(s2, "oauth:github:access"); !errors.Is(err, ErrWrongKey) {
		t.Errorf("other key: %v", err)
	}
}

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	a, err := Load(dir, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Load(dir, noEnv) // the same file again
	if err != nil {
		t.Fatal(err)
	}
	if got, err := b.Open(a.Seal([]byte("x"), "c"), "c"); err != nil || string(got) != "x" {
		t.Errorf("reloaded key: %q %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(filepath.Join(dir, FileName)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("key file mode %v %v", fi.Mode(), err)
		}
	}
	// Many first starts at once agree on one key.
	race := t.TempDir()
	boxes := make([]*Box, 8)
	var wg sync.WaitGroup
	for i := range boxes {
		wg.Go(func() { boxes[i], _ = Load(race, noEnv) })
	}
	wg.Wait()
	sealed := boxes[0].Seal([]byte("x"), "c")
	for i, bx := range boxes {
		if bx == nil {
			t.Fatalf("box %d failed", i)
		}
		if _, err := bx.Open(sealed, "c"); err != nil {
			t.Errorf("box %d has another key", i)
		}
	}
}

func TestEnvKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	env := func(k string) string {
		if k == EnvKey {
			return base64.StdEncoding.EncodeToString(key)
		}
		return ""
	}
	dir := t.TempDir()
	b, err := Load(dir, env)
	if err != nil {
		t.Fatal(err)
	}
	direct, _ := New(key)
	if _, err := direct.Open(b.Seal([]byte("x"), "c"), "c"); err != nil {
		t.Errorf("env key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); !os.IsNotExist(err) {
		t.Error("an env key writes no key file")
	}
	for _, bad := range []string{"not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := Load(dir, func(string) string { return bad }); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir, noEnv); err == nil {
		t.Error("a broken key file must fail")
	}
}

func TestDerive(t *testing.T) {
	k1, k2 := make([]byte, 32), make([]byte, 32)
	k2[0] = 1
	a, _ := New(k1)
	a2, _ := New(k1)
	b, _ := New(k2)
	if !bytes.Equal(a.Derive("audit"), a2.Derive("audit")) || len(a.Derive("audit")) != 32 {
		t.Fatal("same key and purpose must give the same key")
	}
	if bytes.Equal(a.Derive("audit"), a.Derive("other")) || bytes.Equal(a.Derive("audit"), b.Derive("audit")) ||
		bytes.Equal(a.Derive("audit"), k1) {
		t.Fatal("derived keys must differ by purpose and secret, and never be the secret")
	}
}
