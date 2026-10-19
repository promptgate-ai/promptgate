// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Finding counts what one guard found of one kind.
type Finding struct {
	Guard  string
	Action Action
	Kind   string
	Count  int
	Where  string // attachment format, e.g. pdf; empty for message content
}

// Result is the outcome of inspecting one request.
type Result struct {
	// Body is the request to forward: the original, or a copy with
	// masked content.
	Body []byte
	// Rewritten reports that Body is a masked copy.
	Rewritten bool
	// Blocked is set when the request must be refused with Message.
	Blocked  *Finding
	Message  string
	Findings []Finding
	// Vault holds the originals of redacted content; nil when nothing
	// was redacted.
	Vault *Vault
}

// Inspect runs the guards over a request. Request guards run first; a
// block stops inspection at once. A nil Set returns the body unchanged.
func (s *Set) Inspect(body []byte, r *Request) (Result, error) {
	res := Result{Body: body}
	if s == nil {
		return res, nil
	}
	for _, g := range s.guards {
		if g.pre == nil {
			continue
		}
		if kind, msg := g.pre.Precheck(r); kind != "" && res.flag(g, kind, 1, msg, "") {
			return res, nil
		}
	}
	if !s.content || len(body) == 0 {
		return res, nil
	}
	var att func(Attachment) (string, bool)
	if s.attach != nil {
		att = func(a Attachment) (string, bool) { return s.attachment(a, r, &res) }
	}
	out, err := walk(body, func(text, role string) (string, bool) {
		if res.Blocked != nil {
			return "", false
		}
		if s.sized {
			r.Chars += utf8.RuneCountInString(text)
		}
		return s.scan(text, role, "", &res)
	}, att)
	if err != nil || res.Blocked != nil {
		return res, err
	}
	res.Body = out
	for _, g := range s.guards {
		if g.size == nil {
			continue
		}
		if kind, msg := g.size.CheckSize(r.Chars); kind != "" && res.flag(g, kind, 1, msg, "") {
			res.Body, res.Rewritten = body, false
			return res, nil
		}
	}
	return res, nil
}

// scan runs the content guards over one string and masks what they ask
// to. Earlier guards win where matches overlap.
func (s *Set) scan(text, role, where string, res *Result) (string, bool) {
	var masks []Match
	for _, g := range s.guards {
		if g.det == nil || !g.roles[role] {
			continue
		}
		counts := map[string]int{}
		g.det.Detect(text, func(m Match) {
			counts[m.Kind]++
			switch g.Action {
			case Mask:
				masks = append(masks, m)
			case Redact:
				if res.Vault == nil {
					res.Vault = &Vault{}
				}
				if m.Start >= 0 && m.Start < m.End && m.End <= len(text) {
					m.Label = res.Vault.Token(m.Kind, text[m.Start:m.End])
					masks = append(masks, m)
				}
			}
		})
		for _, kind := range sortedKinds(counts) {
			if res.flag(g, kind, counts[kind], "", where) {
				return "", false
			}
		}
	}
	if len(masks) == 0 {
		return "", false
	}
	res.Rewritten = true
	return mask(text, masks), true
}

// flag records a finding; it reports whether the request is blocked.
func (res *Result) flag(g Guard, kind string, n int, msg, where string) bool {
	for i := range res.Findings {
		f := &res.Findings[i]
		if f.Guard == g.Name && f.Kind == kind && f.Where == where && f.Action == g.Action {
			f.Count += n
			return false
		}
	}
	res.Findings = append(res.Findings, Finding{Guard: g.Name, Action: g.Action, Kind: kind, Count: n, Where: where})
	if g.Action != Block {
		return false
	}
	f := res.Findings[len(res.Findings)-1]
	res.Blocked = &f
	if msg == "" {
		msg = "Request blocked by guardrail " + g.Name + ": " + strings.ReplaceAll(kind, "_", " ") + " detected"
		if where != "" {
			msg += " in a " + where + " attachment"
		}
		msg += "."
	}
	res.Message = msg
	return true
}

// mask replaces matches with their label, e.g. "[EMAIL]" or a
// redaction token.
func mask(text string, ms []Match) string {
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].Start < ms[j].Start })
	var b strings.Builder
	last := 0
	for _, m := range ms {
		if m.Start < last || m.End > len(text) || m.Start >= m.End {
			continue // overlaps an earlier match
		}
		b.WriteString(text[last:m.Start])
		if m.Label != "" {
			b.WriteString(m.Label)
		} else {
			b.WriteString(Label(m.Kind))
		}
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String()
}

// Label is the mask of a kind: email → [EMAIL].
func Label(kind string) string { return "[" + strings.ToUpper(kind) + "]" }

func sortedKinds(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Summary renders findings for the log: "secrets: blocked aws_access_key;
// pii: masked email×2".
func (res Result) Summary() string {
	var parts []string
	for _, f := range res.Findings {
		p := f.Guard + ": " + past(f.Action) + " " + f.Kind
		if f.Count > 1 {
			p += "×" + strconv.Itoa(f.Count)
		}
		if f.Where != "" {
			p += " [" + f.Where + "]"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "; ")
}

func past(a Action) string {
	switch a {
	case Block:
		return "blocked"
	case Mask:
		return "masked"
	case Redact:
		return "redacted"
	}
	return "logged"
}
