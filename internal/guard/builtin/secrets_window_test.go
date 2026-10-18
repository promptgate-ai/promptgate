// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

func TestWindowsKeepRegexpSemantics(t *testing.T) {
	key := "ghp_" + pick(36)
	filler := strings.Repeat("word ", 400) // pushes the key past any window edge
	for _, text := range []string{
		filler + key + " " + filler,
		filler + "\n" + key,
		key + "\n" + filler,
	} {
		if got := detect(t, nil, text); len(got) != 1 || got[0] != "github_pat="+key {
			t.Errorf("%d bytes: %v", len(text), got)
		}
	}
	// Curated rules start at word boundaries, window edge or not.
	// (gitleaks' own github_pat rule doesn't require one.)
	curatedOnly := map[string]any{"gitleaks": false}
	for _, text := range []string{"x" + key, filler + "ab" + key + " " + filler} {
		if got := detect(t, curatedOnly, text); len(got) != 0 {
			t.Errorf("mid-word key found: %v", got)
		}
	}
	// A keyword at the end of a long token: the window must not end
	// inside it and fake a $ there.
	blob := strings.Repeat("A", 3000)
	if got := detect(t, nil, "hvs."+blob); len(got) != 0 {
		t.Errorf("truncated token reported: %v", got)
	}
}

func TestAddWindow(t *testing.T) {
	text := "aaaa bbbb cccc dddd eeee"
	ws := addWindow(nil, text, 10, 14, 2) // "cccc", reach 2
	if len(ws) != 1 || text[ws[0].start:ws[0].end] != "bbbb cccc dddd" {
		t.Errorf("window = %q", text[ws[0].start:ws[0].end])
	}
	ws = addWindow(ws, text, 15, 19, 2) // "dddd": overlaps, merges
	if len(ws) != 1 || text[ws[0].start:ws[0].end] != "bbbb cccc dddd eeee" {
		t.Errorf("merged = %+v", ws)
	}
	if ws := addWindow(nil, text, 0, 4, 0); ws[0].start != 0 || ws[0].end != len(text) {
		t.Errorf("default reach: %+v", ws)
	}
}

func TestScanBudget(t *testing.T) {
	old := scanBudget
	t.Cleanup(func() { scanBudget = old })
	scanBudget = func(int) time.Duration { return -time.Second } // already spent
	impl, err := newSecrets(nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []guard.Match
	impl.(*secrets).Detect("token "+"ghp_"+pick(36), func(m guard.Match) { got = append(got, m) })
	if len(got) != 1 || got[0].Kind != "incomplete_scan" || got[0].Start != got[0].End {
		t.Errorf("budget: %+v", got)
	}
	if b := realBudget(200 << 10); b < 90*time.Millisecond || b > 110*time.Millisecond {
		t.Errorf("budget for 200 KiB = %v", b)
	}
}

// Text built to wake every rule finishes within the budget or says it
// didn't — it never runs unbounded.
func TestAdversarialText(t *testing.T) {
	old := scanBudget
	t.Cleanup(func() { scanBudget = old })
	scanBudget = realBudget
	impl, err := newSecrets(map[string]any{"exclude": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	s := impl.(*secrets)
	var kw []string
	for _, r := range s.rules {
		kw = append(kw, r.keywords...)
	}
	unit := strings.Join(kw, " = '") + "\n"
	text := strings.Repeat(unit, 200<<10/len(unit)+1)[:200<<10]
	start := time.Now()
	incomplete := false
	s.Detect(text, func(m guard.Match) { incomplete = incomplete || m.Kind == "incomplete_scan" })
	took := time.Since(start)
	if took > scanBudget(len(text))+time.Second {
		t.Errorf("took %v (incomplete=%v)", took, incomplete)
	}
	t.Logf("adversarial 200 KiB: %v, incomplete=%v", took, incomplete)
}
