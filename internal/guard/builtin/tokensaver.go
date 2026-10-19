// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"errors"

	"github.com/promptgate-ai/promptgate/internal/guard"
)

// tokenSaver trims what agents send back as tool results: terminal
// escape codes and progress bars, trailing whitespace and blank-line
// runs, output repeated from earlier in the conversation, and — when
// set — output beyond a size, keeping its head and tail. Every rule is
// deterministic, so an unchanged history stays byte-identical from turn
// to turn and provider prompt caches keep hitting.
type tokenSaver struct {
	StripANSI     *bool `yaml:"strip_ansi"`       // default true
	Squeeze       *bool `yaml:"squeeze"`          // default true
	DedupeMin     *int  `yaml:"dedupe_min_bytes"` // default 1024; 0 turns dedupe off
	TruncateBytes int   `yaml:"truncate_bytes"`   // 0: no truncation
	HeadBytes     int   `yaml:"head_bytes"`       // default 3/4 of truncate_bytes
	TailBytes     int   `yaml:"tail_bytes"`       // default 1/4 of truncate_bytes

	ansi, squeeze bool
	dedupe        int
}

// Kinds of cuts.
const (
	cutANSI     = "ansi"
	cutSqueeze  = "whitespace"
	cutDedupe   = "duplicate"
	cutTruncate = "truncate"
)

func newTokenSaver(settings map[string]any) (any, error) {
	t := &tokenSaver{}
	if err := guard.Decode(settings, t); err != nil {
		return nil, err
	}
	t.ansi = t.StripANSI == nil || *t.StripANSI
	t.squeeze = t.Squeeze == nil || *t.Squeeze
	t.dedupe = 1024
	if t.DedupeMin != nil {
		t.dedupe = *t.DedupeMin
	}
	switch {
	case t.dedupe < 0 || t.TruncateBytes < 0 || t.HeadBytes < 0 || t.TailBytes < 0:
		return nil, errors.New("byte sizes must not be negative")
	case t.TruncateBytes == 0 && (t.HeadBytes > 0 || t.TailBytes > 0):
		return nil, errors.New("head_bytes and tail_bytes need truncate_bytes")
	case t.TruncateBytes > 0 && t.HeadBytes == 0 && t.TailBytes == 0:
		t.HeadBytes, t.TailBytes = t.TruncateBytes*3/4, t.TruncateBytes/4
	case t.TruncateBytes > 0 && t.HeadBytes+t.TailBytes > t.TruncateBytes:
		return nil, errors.New("head_bytes + tail_bytes must not exceed truncate_bytes")
	}
	if !t.ansi && !t.squeeze && t.dedupe == 0 && t.TruncateBytes == 0 {
		return nil, errors.New("every rule is off")
	}
	return t, nil
}

func (t *tokenSaver) Transform(text string, r *guard.Request) (string, []guard.Cut) {
	var cuts []guard.Cut
	step := func(kind, out string) {
		if len(out) < len(text) {
			cuts = append(cuts, guard.Cut{Kind: kind, Bytes: len(text) - len(out)})
		}
		text = out
	}
	if t.ansi {
		step(cutANSI, stripANSI(text))
	}
	if t.squeeze {
		step(cutSqueeze, squeeze(text))
	}
	if t.dedupe > 0 && len(text) >= t.dedupe {
		step(cutDedupe, t.dedup(text, r))
	}
	if t.TruncateBytes > 0 && len(text) > t.TruncateBytes {
		step(cutTruncate, truncate(text, t.HeadBytes, t.TailBytes))
	}
	return text, cuts
}

// dupNote replaces output the request already contains.
const dupNote = "[Same output as an earlier tool result; repeated copy removed by PromptGate.]"

// dedup keeps the first copy of a tool output and replaces later ones:
// the history before stays untouched, so cached prefixes stay valid.
func (t *tokenSaver) dedup(text string, r *guard.Request) string {
	// Keyed by the text itself: a hash collision must never drop output.
	seen := r.Memo("token_saver.seen", func() any { return map[string]bool{} }).(map[string]bool)
	if seen[text] {
		return dupNote
	}
	seen[text] = true
	return text
}
