// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package update checks for new releases and replaces the running binary.
//
// Trust chain: the release workflow signs checksums.txt with an Ed25519
// key whose public half is compiled into the binary. An update is only
// installed when the signature over checksums.txt verifies AND the
// downloaded archive matches its line in that file.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Manifest is version.json at the root of install.promptgate.dev.
type Manifest struct {
	Name       string    `json:"name"`
	Version    string    `json:"version"` // tag, e.g. "v0.1.0"
	ReleasedAt time.Time `json:"released_at"`
	Repo       string    `json:"repo"`
	// Headline is one line about this release, for promptgate.dev.
	Headline string `json:"headline,omitempty"`
	Install  string `json:"install"`
	// Platforms maps "<os>/<arch>" to the binary of this version.
	Platforms map[string]string `json:"platforms"`
	Checksums string            `json:"checksums"`
	Signature string            `json:"signature"`
	// Latest mirrors Platforms (plus "checksums" and "signature") under
	// the moving /latest/ path, for scripts that always want the newest.
	Latest map[string]string `json:"latest"`
}

// maxDownload bounds every download (binaries are ~14 MB).
const maxDownload = 256 << 20

func get(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "promptgate-updater")
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDownload {
		return nil, fmt.Errorf("GET %s: response too large", url)
	}
	return data, nil
}

// FetchManifest downloads and validates version.json.
func FetchManifest(ctx context.Context, c *http.Client, url string) (*Manifest, error) {
	raw, err := get(ctx, c, url)
	if err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("update: bad manifest: %w", err)
	}
	if _, ok := parseVersion(m.Version); !ok || m.Checksums == "" || m.Signature == "" || len(m.Platforms) == 0 {
		return nil, fmt.Errorf("update: incomplete manifest at %s", url)
	}
	return &m, nil
}

// Newer reports whether candidate is a higher semantic version than
// current. Development builds ("dev") are never considered older.
func Newer(candidate, current string) bool {
	c, ok1 := parseVersion(candidate)
	r, ok2 := parseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range 3 {
		if c.nums[i] != r.nums[i] {
			return c.nums[i] > r.nums[i]
		}
	}
	// Same core: a release beats its pre-release (1.0.0 > 1.0.0-rc.1).
	return c.pre == "" && r.pre != "" || (c.pre != "" && r.pre != "" && c.pre > r.pre)
}

type version struct {
	nums [3]int
	pre  string
}

func parseVersion(s string) (version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	core, pre, _ := strings.Cut(s, "-")
	core, _, _ = strings.Cut(core, "+")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return version{}, false
	}
	var v version
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return version{}, false
		}
		v.nums[i] = n
	}
	v.pre = pre
	return v, true
}
