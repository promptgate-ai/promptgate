// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"context"
	"slices"

	"github.com/promptgate-ai/promptgate/internal/llm"
)

// LLM lets guards ask a model, through a provider of the gateway's
// config with its server-side key.
type LLM interface {
	Chat(ctx context.Context, provider, model string, req *llm.Request) (*llm.Response, error)
}

// Preparer is a guard that looks at a request's content as a whole
// before it is scanned — e.g. to ask a model about every message at once
// rather than one call per string. It returns the Detector to use for
// this request, or a Failure when it couldn't prepare one.
type Preparer interface {
	Prepare(texts []string, r *Request) (Detector, *Failure)
	// Provider names the provider the guard calls, checked against the
	// config when it loads.
	Provider() string
}

// Failure is a preparer that couldn't do its job. Block refuses the
// request; otherwise it passes, and the failure is logged.
type Failure struct {
	Kind, Message string
	Block         bool
}

// prepare runs the preparers: one walk collects the content strings —
// and the attachments' text, when a guard that reads them prepares —
// then each preparer gets those of its roles. It reports whether the
// request is blocked.
func (s *Set) prepare(body []byte, r *Request, res *Result, walkDoc walkFunc) (bool, error) {
	type item struct{ text, role, where string }
	var items []item
	var att func(Attachment) (string, bool)
	if s.attach != nil && !s.attach.block && slices.ContainsFunc(s.guards, func(g Guard) bool { return g.prep != nil && g.read }) {
		att = func(a Attachment) (string, bool) {
			if x := s.readAttachment(a, r); x.unreadable == "" && s.attachRoles[a.Role] {
				items = append(items, item{x.text, a.Role, string(x.format)})
			}
			return "", false
		}
	}
	if _, err := walkDoc(body, func(text, role string) (string, bool) {
		items = append(items, item{text, role, ""})
		return "", false
	}, att); err != nil {
		return false, err
	}
	for _, g := range s.guards {
		if g.prep == nil {
			continue
		}
		var texts []string
		for _, it := range items {
			if g.reads(it.role, it.where) && (it.where == "" || g.read) {
				texts = append(texts, it.text)
			}
		}
		det, fail := g.prep.Prepare(texts, r)
		if fail != nil {
			a := Log
			if fail.Block {
				a = Block
			}
			f := g
			f.Action = a
			if res.flag(f, fail.Kind, 1, fail.Message, "") {
				return true, nil
			}
			continue
		}
		if r.prepared == nil {
			r.prepared = map[string]Detector{}
		}
		r.prepared[g.Name] = det
	}
	return false, nil
}

// Providers lists the providers the set's guards call.
func (s *Set) Providers() []string {
	if s == nil {
		return nil
	}
	var out []string
	for _, g := range s.guards {
		if g.prep != nil {
			out = append(out, g.prep.Provider())
		}
	}
	return out
}
