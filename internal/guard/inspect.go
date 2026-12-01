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
	Saved  int    // bytes a transformer removed (or would have, with log)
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
	Status   int // HTTP status for a block; 0 means the default
	Findings []Finding
	// Vault holds the originals of redacted content; nil when nothing
	// was redacted.
	Vault *Vault
	// Saved is what transformers removed; DrySaved what those in log
	// mode would have removed. Bytes.
	Saved, DrySaved int
}

// Inspect runs the guards over a request. Request guards run first; a
// block stops inspection at once. A nil Set returns the body unchanged.
func (s *Set) Inspect(body []byte, r *Request) (Result, error) {
	res := Result{Body: body}
	if s == nil {
		return res, nil
	}
	var att func(Attachment) (string, bool)
	if s.attach != nil {
		att = func(a Attachment) (string, bool) { return s.attachment(a, r, &res) }
	}
	rewrite := func(doc []byte, fn func(text, role string) (string, bool), _ func(Attachment) (string, bool)) ([]byte, error) {
		return walk(doc, fn, att)
	}
	return s.inspect(body, r, &res, true, walk, rewrite)
}

// walkFunc visits a document's content strings with their roles, and
// its attachments when att is given and the document has them.
type walkFunc func(doc []byte, fn func(text, role string) (string, bool), att func(Attachment) (string, bool)) ([]byte, error)

// inspect runs the guards; collect reads the strings for preparers,
// rewrite is the pass that masks and reads attachments.
func (s *Set) inspect(body []byte, r *Request, res *Result, request bool, collect, rewrite walkFunc) (Result, error) {
	for _, g := range s.guards {
		if g.pre == nil || !request {
			continue
		}
		if kind, msg := g.pre.Precheck(r); kind != "" && res.flag(g, kind, 1, msg, "") {
			return *res, nil
		}
	}
	if !s.content || len(body) == 0 {
		return *res, nil
	}
	if s.prepared {
		if blocked, err := s.prepare(body, r, res, collect); blocked || err != nil {
			return *res, err
		}
	}
	out, err := rewrite(body, func(text, role string) (string, bool) {
		if res.Blocked != nil {
			return "", false
		}
		return s.scan(text, role, "", res, r)
	}, nil)
	if err != nil || res.Blocked != nil {
		return *res, err
	}
	res.Body = out
	for _, g := range s.guards {
		if g.size == nil || !request {
			continue
		}
		if kind, msg := g.size.CheckSize(r.Chars); kind != "" && res.flag(g, kind, 1, msg, "") {
			res.Body, res.Rewritten = body, false
			return *res, nil
		}
	}
	return *res, nil
}

// scan runs the content guards over one string: transformers first,
// then detectors over what they left, masking what they ask to. Earlier
// detectors win where matches overlap.
func (s *Set) scan(text, role, where string, res *Result, r *Request) (string, bool) {
	changed := false
	for _, g := range s.guards {
		if g.tr == nil || !g.roles[role] || where != "" {
			continue
		}
		g := g.forRole(role)
		out, cuts := g.tr.Transform(text, r)
		for _, c := range cuts {
			res.cut(g, c)
		}
		if g.Action != Log && out != text {
			text, changed = out, true
		}
	}
	if s.sized && where == "" { // what reaches the model, before masks
		r.Chars += utf8.RuneCountInString(text)
	}
	var masks []Match
	for _, g := range s.guards {
		det := g.det
		if g.prep != nil {
			det = r.prepared[g.Name] // nil when preparing failed
		}
		if det == nil || !g.reads(role, where) {
			continue
		}
		g := g.forRole(role)
		counts := map[string]int{}
		found := func(m Match) {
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
		}
		if rd, ok := det.(ReadDetector); ok {
			rd.DetectRead(text, role == RoleTool || where != "", found)
		} else {
			det.Detect(text, found)
		}
		for _, kind := range sortedKinds(counts) {
			if res.flag(g, kind, counts[kind], "", where) {
				return "", false
			}
		}
	}
	if len(masks) == 0 {
		res.Rewritten = res.Rewritten || changed
		return text, changed
	}
	res.Rewritten = true
	return mask(text, masks), true
}

// cut books what a transformer removed.
func (res *Result) cut(g Guard, c Cut) {
	if g.Action == Log {
		res.DrySaved += c.Bytes
	} else {
		res.Saved += c.Bytes
	}
	for i := range res.Findings {
		f := &res.Findings[i]
		if f.Guard == g.Name && f.Kind == c.Kind && f.Action == g.Action {
			f.Count++
			f.Saved += c.Bytes
			return
		}
	}
	res.Findings = append(res.Findings, Finding{Guard: g.Name, Action: g.Action, Kind: c.Kind, Count: 1, Saved: c.Bytes})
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
	res.Blocked, res.Status = &f, g.status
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
		if m.End > len(text) || m.Start >= m.End {
			continue
		}
		if m.Start < last { // overlaps an earlier match: covered by its label
			last = max(last, m.End)
			continue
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
		if f.Saved > 0 {
			p += " (" + sizeText(f.Saved) + ")"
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
	case Apply:
		return "trimmed"
	}
	return "logged"
}

// sizeText renders a byte count for the log: 812 B, 47.1 KB, 3.2 MB.
func sizeText(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n) + " B"
	case n < 1_000_000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + " KB"
	}
	return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + " MB"
}
