// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package password

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h, err := HashWith("correct horse battery", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "pbkdf2-sha256$1000$") || strings.Contains(h, "correct") {
		t.Fatalf("hash %q", h)
	}
	if ok, err := Verify(h, "correct horse battery"); !ok || err != nil {
		t.Errorf("right password: %v %v", ok, err)
	}
	if ok, _ := Verify(h, "correct horse batterY"); ok {
		t.Error("wrong password accepted")
	}
	h2, _ := HashWith("correct horse battery", 1000)
	if h2 == h {
		t.Error("salts must differ")
	}
	for _, bad := range []string{"", "md5$1$a$b", "pbkdf2-sha256$x$a$b", "pbkdf2-sha256$0$a$b", "pbkdf2-sha256$1000$!!$b", "pbkdf2-sha256$1000$YQ$"} {
		if _, err := Verify(bad, "x"); err == nil {
			t.Errorf("%q must fail", bad)
		}
	}
}

func TestDefaultIterations(t *testing.T) {
	h, err := Hash("a long enough one")
	if err != nil || !strings.HasPrefix(h, "pbkdf2-sha256$600000$") {
		t.Fatalf("%q %v", h, err)
	}
	if ok, _ := Verify(h, "a long enough one"); !ok {
		t.Error("verify")
	}
	Burn("x") // must not panic
}

func TestCheck(t *testing.T) {
	for pw, ok := range map[string]bool{
		"short":                  false,
		"twelve chars":           true,
		" leading space pw":      false,
		"trailing space pw ":     false,
		strings.Repeat("ä", 12):  true,
		strings.Repeat("x", 257): false,
	} {
		if err := Check(pw); (err == nil) != ok {
			t.Errorf("%q: %v", pw, err)
		}
	}
}

func TestRandom(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		p := Random(20)
		if len(p) != 20 || strings.ContainsAny(p, "0O1lI") || seen[p] {
			t.Fatalf("%q", p)
		}
		seen[p] = true
	}
}
