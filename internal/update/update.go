// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"crypto/ed25519"
	_ "embed"
	"fmt"
	"net/http"
	"path"
	"time"
)

// DefaultManifestURL is where releases publish version.json.
const DefaultManifestURL = "https://install.promptgate.dev/version.json"

// releasePublicKey verifies release signatures (see tools/signrelease).
//
//go:embed release.pub
var releasePublicKey string

// ReleaseKey returns the compiled-in release verification key.
func ReleaseKey() (ed25519.PublicKey, error) { return ParsePublicKey(releasePublicKey) }

// Updater checks for and installs releases.
type Updater struct {
	Client      *http.Client
	ManifestURL string
	PublicKey   ed25519.PublicKey
	Current     string // running version
	GOOS        string
	GOARCH      string
}

// NewUpdater returns an Updater with sane network timeouts.
func NewUpdater(manifestURL, current, goos, goarch string, pub ed25519.PublicKey) *Updater {
	return &Updater{
		Client:      &http.Client{Timeout: 5 * time.Minute},
		ManifestURL: manifestURL, PublicKey: pub, Current: current, GOOS: goos, GOARCH: goarch,
	}
}

// Check fetches the manifest and reports whether it is newer.
func (u *Updater) Check(ctx context.Context) (*Manifest, bool, error) {
	m, err := FetchManifest(ctx, u.Client, u.ManifestURL)
	if err != nil {
		return nil, false, err
	}
	return m, Newer(m.Version, u.Current), nil
}

// Download fetches and verifies the binary for this platform. Nothing
// touches the disk until every check has passed.
func (u *Updater) Download(ctx context.Context, m *Manifest) ([]byte, error) {
	url, ok := m.Platforms[u.GOOS+"/"+u.GOARCH]
	if !ok {
		return nil, fmt.Errorf("update: release %s has no build for %s/%s", m.Version, u.GOOS, u.GOARCH)
	}
	checksums, err := get(ctx, u.Client, m.Checksums)
	if err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	sig, err := get(ctx, u.Client, m.Signature)
	if err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	if err := VerifySignature(u.PublicKey, checksums, sig); err != nil {
		return nil, err
	}
	sums, err := ParseChecksums(checksums)
	if err != nil {
		return nil, err
	}
	name := path.Base(url)
	want, ok := sums[name]
	if !ok {
		return nil, fmt.Errorf("update: %s is not listed in the signed checksums", name)
	}
	bin, err := get(ctx, u.Client, url)
	if err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	if err := VerifyChecksum(bin, want); err != nil {
		return nil, err
	}
	return bin, nil
}
