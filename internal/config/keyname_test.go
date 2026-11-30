// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
)

func TestKeyNames(t *testing.T) {
	hash := "sha256:" + strings.Repeat("a", 64)
	for _, name := range []string{"ci", "Sascha's laptop", "team/backend", "ключ", "a@b.example"} {
		if err := checkKeyName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for name, want := range map[string]string{
		"a\nb": "control", "a\x00b": "control", "a​b": "invisible", "a‮b": "invisible",
		" a": "spaces", strings.Repeat("x", 129): "at most 128",
	} {
		if err := checkKeyName(name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", name, err, want)
		}
	}
	if errs := validateKeys([]Key{{Name: "a\nb", Hash: hash}}); len(errs) != 1 {
		t.Errorf("validateKeys: %v", errs)
	}
}
