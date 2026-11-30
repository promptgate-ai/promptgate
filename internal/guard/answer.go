// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import "strings"

// Answers are the guards of the set that read the model's answer —
// text and tool-call arguments — rather than the request; nil when
// none applies.
func (s *Set) Answers() *AnswerCheck {
	if s == nil || len(s.answers) == 0 {
		return nil
	}
	return &AnswerCheck{guards: s.answers}
}

// AnswerCheck reads pieces of an answer. It is safe for concurrent use.
type AnswerCheck struct{ guards []Guard }

// Check runs the answer guards over text and reports what they found;
// block is true when a guard that found something blocks.
func (a *AnswerCheck) Check(text string) (fs []Finding, block bool) {
	for _, g := range a.guards {
		if g.det == nil {
			continue
		}
		kinds := map[string]int{}
		g.det.Detect(text, func(m Match) { kinds[m.Kind]++ })
		for _, k := range sortedKinds(kinds) {
			fs = append(fs, Finding{Guard: g.Name, Action: g.Action, Kind: k, Count: kinds[k], Where: "answer"})
		}
		block = block || len(kinds) > 0 && g.Action == Block
	}
	return fs, block
}

// Suspect reports whether some answer guard wants to see more of text
// before any of it goes out.
func (a *AnswerCheck) Suspect(text string) bool {
	for _, g := range a.guards {
		if s, ok := g.det.(Suspector); ok && s.Suspect(text) {
			return true
		}
	}
	return false
}

// Message is what a client gets for a blocked answer.
func (a *AnswerCheck) Message(fs []Finding) string {
	for _, f := range fs {
		if f.Action == Block {
			return "Answer blocked by guardrail " + f.Guard + ": the model wrote " + strings.ReplaceAll(f.Kind, "_", " ") +
				" — a command an agent shouldn't run"
		}
	}
	return ""
}
