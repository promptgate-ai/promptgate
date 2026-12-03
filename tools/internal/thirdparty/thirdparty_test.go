// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package thirdparty

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLicenseText(t *testing.T) {
	dir := t.TempDir()
	if _, err := LicenseText(dir); err == nil {
		t.Error("missing license must fail")
	}
	_ = os.WriteFile(filepath.Join(dir, "COPYING"), []byte("  BSD text \n"), 0o600)
	if s, err := LicenseText(dir); err != nil || s != "BSD text" {
		t.Errorf("%q %v", s, err)
	}
}
