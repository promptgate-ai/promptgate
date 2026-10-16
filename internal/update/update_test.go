// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// release serves a complete signed release in the bucket layout and
// returns the version.json URL.
func release(t *testing.T, priv ed25519.PrivateKey, mutate func(files map[string][]byte)) string {
	t.Helper()
	files := map[string][]byte{
		"promptgate-linux-amd64":       []byte("NEW-BINARY"),
		"promptgate-windows-amd64.exe": []byte("NEW-EXE"),
	}
	var sums strings.Builder
	for name, data := range files {
		h := sha256.Sum256(data)
		sums.WriteString(hex.EncodeToString(h[:]) + "  " + name + "\n")
	}
	files["checksums.txt"] = []byte(sums.String())
	files["checksums.txt.sig"] = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, files["checksums.txt"])))
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version.json" {
			dir := srv.URL + "/v0.2.0/"
			_ = json.NewEncoder(w).Encode(Manifest{Name: "promptgate", Version: "v0.2.0",
				Checksums: dir + "checksums.txt", Signature: dir + "checksums.txt.sig",
				Platforms: map[string]string{
					"linux/amd64":   dir + "promptgate-linux-amd64",
					"windows/amd64": dir + "promptgate-windows-amd64.exe",
				}})
			return
		}
		if data, ok := files[strings.TrimPrefix(r.URL.Path, "/v0.2.0/")]; ok {
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	if mutate != nil {
		mutate(files)
	}
	return srv.URL + "/version.json"
}

func TestCheckAndDownload(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	url := release(t, priv, nil)
	for goos, want := range map[string]string{"linux": "NEW-BINARY", "windows": "NEW-EXE"} {
		u := NewUpdater(url, "0.1.0", goos, "amd64", pub)
		m, newer, err := u.Check(context.Background())
		if err != nil || !newer || m.Version != "v0.2.0" {
			t.Fatalf("check: %v %v %v", m, newer, err)
		}
		bin, err := u.Download(context.Background(), m)
		if err != nil || string(bin) != want {
			t.Fatalf("%s download: %q %v", goos, bin, err)
		}
	}
	u := NewUpdater(url, "0.2.0", "linux", "amd64", pub)
	if _, newer, _ := u.Check(context.Background()); newer {
		t.Error("same version is not newer")
	}
	u.GOARCH = "riscv64"
	m, _, _ := u.Check(context.Background())
	if _, err := u.Download(context.Background(), m); err == nil {
		t.Error("missing platform must fail")
	}
}

func TestRejectsWrongKeyAndTampering(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	u := NewUpdater(release(t, priv, nil), "0.1.0", "linux", "amd64", otherPub)
	m, _, _ := u.Check(context.Background())
	if _, err := u.Download(context.Background(), m); !errors.Is(err, ErrBadSignature) {
		t.Errorf("foreign key: %v", err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	url := release(t, priv, func(files map[string][]byte) {
		files["promptgate-linux-amd64"] = []byte("EVIL")
	})
	u = NewUpdater(url, "0.1.0", "linux", "amd64", pub)
	m, _, _ = u.Check(context.Background())
	if _, err := u.Download(context.Background(), m); !errors.Is(err, ErrBadChecksum) {
		t.Errorf("tampered archive: %v", err)
	}
}

func TestNewer(t *testing.T) {
	cases := map[[2]string]bool{
		{"0.2.0", "0.1.9"}: true, {"v1.0.0", "0.9.9"}: true, {"0.1.0", "0.1.0"}: false,
		{"1.0.0", "1.0.0-rc.1"}: true, {"1.0.0-rc.2", "1.0.0-rc.1"}: true, {"1.0.0-rc.1", "1.0.0"}: false,
		{"0.1.0", "dev"}: false, {"garbage", "0.1.0"}: false, {"1.2", "1.0.0"}: false, {"1.0.0+meta", "0.9.0"}: true,
	}
	for c, want := range cases {
		if got := Newer(c[0], c[1]); got != want {
			t.Errorf("Newer(%q, %q) = %v, want %v", c[0], c[1], got, want)
		}
	}
}

func TestReplace(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		dir := t.TempDir()
		exe := filepath.Join(dir, "promptgate")
		_ = os.WriteFile(exe, []byte("OLD"), 0o755)
		if err := Replace(exe, []byte("NEW"), goos); err != nil {
			t.Fatalf("%s: %v", goos, err)
		}
		if got, _ := os.ReadFile(exe); string(got) != "NEW" {
			t.Errorf("%s: binary = %q", goos, got)
		}
		_, oldErr := os.Stat(exe + ".old")
		if (goos == "windows") != (oldErr == nil) {
			t.Errorf("%s: .old presence wrong (%v)", goos, oldErr)
		}
	}
	if err := Replace(filepath.Join(t.TempDir(), "missing-dir", "x"), []byte("x"), "linux"); err == nil {
		t.Error("unwritable target must fail")
	}
}

func TestManagedBy(t *testing.T) {
	for exe, managed := range map[string]bool{
		"/opt/homebrew/bin/promptgate": true, "/usr/local/Cellar/promptgate/0.1.0/bin/promptgate": true,
		"/usr/bin/promptgate": true, "/home/sk/.local/bin/promptgate": false, `C:\Tools\promptgate.exe`: false,
	} {
		if (ManagedBy(exe) != "") != managed {
			t.Errorf("ManagedBy(%q) = %q", exe, ManagedBy(exe))
		}
	}
}

func TestParsingErrors(t *testing.T) {
	if _, err := ParsePublicKey("nope"); err == nil {
		t.Error("bad public key")
	}
	if _, err := ReleaseKey(); err != nil {
		t.Errorf("compiled-in release key: %v", err)
	}
	if _, err := ParseChecksums([]byte("short  file\n")); err == nil {
		t.Error("bad checksums line")
	}
	if VerifyChecksum([]byte("x"), "zz") == nil {
		t.Error("bad hex")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad.json" {
			_, _ = w.Write([]byte(`{"version":"x"}`))
			return
		}
		http.Error(w, "nope", 500)
	}))
	defer srv.Close()
	for _, p := range []string{"/bad.json", "/500"} {
		if _, err := FetchManifest(context.Background(), srv.Client(), srv.URL+p); err == nil {
			t.Errorf("%s: expected error", p)
		}
	}
}

func TestManifestAndListingErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{not json"))
	}))
	defer srv.Close()
	if _, err := FetchManifest(context.Background(), srv.Client(), srv.URL); err == nil {
		t.Error("malformed JSON must fail")
	}

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	url := release(t, priv, nil)
	u := NewUpdater(url, "0.1.0", "linux", "amd64", pub)
	m, _, err := u.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m.Platforms["linux/amd64"] = strings.Replace(m.Platforms["linux/amd64"], "promptgate-linux-amd64", "unlisted-binary", 1)
	if _, err := u.Download(context.Background(), m); err == nil || !strings.Contains(err.Error(), "not listed") {
		t.Errorf("unlisted binary: %v", err)
	}
	m.Checksums = url + "/missing"
	if _, err := u.Download(context.Background(), m); err == nil {
		t.Error("missing checksums must fail")
	}
}
