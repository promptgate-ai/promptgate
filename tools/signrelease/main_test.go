// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeygenSignVerify(t *testing.T) {
	dir := t.TempDir()
	pub, priv := filepath.Join(dir, "release.pub"), filepath.Join(dir, "release.key")
	data, sig := filepath.Join(dir, "checksums.txt"), filepath.Join(dir, "checksums.txt.sig")
	if err := run([]string{"keygen", "-pub", pub, "-priv", priv}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(priv); info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("private key perms = %v", info.Mode().Perm())
	}
	key, _ := os.ReadFile(priv)
	env := func(string) string { return string(key) }
	_ = os.WriteFile(data, []byte("abc  file.tar.gz\n"), 0o644)
	if err := run([]string{"sign", "-in", data, "-out", sig}, env, nil); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"verify", "-in", data, "-sig", sig, "-pub", pub}, nil, &out); err != nil || !strings.Contains(out.String(), "OK") {
		t.Fatalf("verify: %v %s", err, out.String())
	}
	_ = os.WriteFile(data, []byte("tampered\n"), 0o644)
	if err := run([]string{"verify", "-in", data, "-sig", sig, "-pub", pub}, nil, &out); err == nil {
		t.Error("tampered file must fail verification")
	}
}

func TestErrors(t *testing.T) {
	cases := [][]string{
		{}, {"bogus"}, {"sign", "-in", "x", "-out", "y"}, {"verify", "-pub", "/missing"}, {"keygen", "-badflag"},
	}
	for _, args := range cases {
		if err := run(args, func(string) string { return "not-a-key" }, &bytes.Buffer{}); err == nil {
			t.Errorf("%v: expected error", args)
		}
	}
}
