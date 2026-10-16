// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package version

import (
	"runtime"
	"strings"
	"testing"
)

func TestGetAndString(t *testing.T) {
	old := [3]string{Version, Commit, Date}
	t.Cleanup(func() { Version, Commit, Date = old[0], old[1], old[2] })
	Version, Commit, Date = "1.2.3", "abc123", "2026-10-16"

	info := Get()
	if info.Version != "1.2.3" || info.OS != runtime.GOOS || info.Arch != runtime.GOARCH {
		t.Fatalf("unexpected info: %+v", info)
	}
	s := info.String()
	for _, want := range []string{"promptgate 1.2.3", "commit abc123", "built 2026-10-16", runtime.GOOS} {
		if !strings.Contains(s, want) {
			t.Errorf("%q missing %q", s, want)
		}
	}
}
