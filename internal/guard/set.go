// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// SizeChecker judges the total content size, known after the walk.
type SizeChecker interface {
	CheckSize(chars int) (kind, msg string)
}

// Guard is one configured guard.
type Guard struct {
	Name    string
	Action  Action
	order   int
	det     Detector
	pre     Prechecker
	size    SizeChecker
	roles   map[string]bool   // content roles the detector reads
	perRole map[string]Action // actions set per role; Action for the rest
	tr      Transformer
	prep    Preparer
	status  int           // block status; 0: the default
	attach  *attachPolicy // the attachments rule
	answers bool          // reads answers, not requests
	read    bool          // reads tool results and attachments only
}

// Set is the guards that apply to one scope, in order. A nil Set
// checks nothing.
type Set struct {
	guards   []Guard
	content  bool // some guard reads content
	sized    bool // some guard needs the character count
	prepared bool // some guard prepares per request

	attach      *attachPolicy // nil: attachments are skipped
	attachGuard Guard         // reports attachment findings
	attachRoles map[string]bool

	answers []Guard // guards that read the model's answer
}

// Build configures the guards named in rules.
func Build(rules config.GuardRules) (*Set, error) {
	s := &Set{}
	names := make([]string, 0, len(rules))
	for n := range rules {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		g, on, err := build(name, rules[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if g.attach != nil {
			if on {
				s.attach, s.attachGuard, s.attachRoles = g.attach, g, g.roles
				s.attach.block = g.Action == Block
			} else {
				s.attach = &attachPolicy{} // explicitly off
			}
			continue
		}
		if on && g.answers {
			s.answers = append(s.answers, g)
			continue
		}
		if on {
			s.guards = append(s.guards, g)
			s.content = s.content || g.det != nil || g.size != nil || g.tr != nil || g.prep != nil
			s.prepared = s.prepared || g.prep != nil
			s.sized = s.sized || g.size != nil
		}
	}
	sort.SliceStable(s.guards, func(i, j int) bool { return s.guards[i].order < s.guards[j].order })
	switch {
	case s.attach != nil && s.attach.maxBytes == 0: // enabled: false
		s.attach = nil
	case s.attach == nil && s.content:
		// Content guards read attachments too unless told otherwise.
		s.attach = defaultAttachments()
		s.attachGuard = Guard{Name: AttachmentsGuard, Action: Log}
		s.attachRoles = allRoles()
	}
	if s.attach != nil {
		s.content = true
	}
	if len(s.guards) == 0 && s.attach == nil && len(s.answers) == 0 {
		return nil, nil
	}
	return s, nil
}

func build(name string, rule config.GuardRule) (Guard, bool, error) {
	spec, ok := lookup(name)
	if !ok {
		return Guard{}, false, fmt.Errorf("unknown guardrail (available: %s)", strings.Join(Names(), ", "))
	}
	settings := map[string]any{}
	for k, v := range rule {
		settings[k] = v
	}
	if listsEmpty(spec, settings) {
		return Guard{}, false, nil
	}
	on := true
	if v, ok := settings["enabled"]; ok {
		b, isBool := v.(bool)
		if !isBool {
			return Guard{}, false, fmt.Errorf("enabled must be true or false")
		}
		on = b
		delete(settings, "enabled")
	}
	action := spec.Actions[0]
	if v, ok := settings["action"]; ok {
		a, _ := v.(string)
		if !slices.Contains(actions(spec), Action(a)) {
			return Guard{}, false, fmt.Errorf("action %v is not one of %s", v, joinActions(actions(spec)))
		}
		action = Action(a)
		delete(settings, "action")
	}
	roles, perRole, err := rolesSetting(settings, spec.Roles, actions(spec))
	if err != nil {
		return Guard{}, false, err
	}
	impl, err := spec.New(settings)
	if err != nil {
		return Guard{}, false, err
	}
	g := Guard{Name: name, Action: action, order: spec.Order, roles: roles, perRole: perRole, status: spec.Status, answers: spec.Answers, read: spec.Read}
	if ap, ok := impl.(*attachPolicy); ok {
		g.attach = ap
		return g, on, nil
	}
	g.det, _ = impl.(Detector)
	g.pre, _ = impl.(Prechecker)
	g.size, _ = impl.(SizeChecker)
	g.tr, _ = impl.(Transformer)
	g.prep, _ = impl.(Preparer)
	if g.det == nil && g.pre == nil && g.size == nil && g.tr == nil && g.prep == nil {
		return Guard{}, false, fmt.Errorf("guard implements no check")
	}
	return g, on, nil
}

func allRoles() map[string]bool {
	out := map[string]bool{}
	for _, r := range Roles {
		out[r] = true
	}
	return out
}

// rolesSetting reads the common `roles` setting: a list of roles, or
// a mapping of roles to their actions — { user: block, tool: mask }.
func rolesSetting(settings map[string]any, def []string, valid []Action) (map[string]bool, map[string]Action, error) {
	list := def
	var perRole map[string]Action
	if v, ok := settings["roles"]; ok {
		delete(settings, "roles")
		items, isList := v.([]any)
		byRole, isMap := v.(map[string]any)
		if r, ok := v.(config.GuardRule); ok { // as the YAML decoder writes it
			byRole, isMap = r, true
		}
		if !isList && !isMap || len(items) == 0 && len(byRole) == 0 {
			return nil, nil, fmt.Errorf("roles must be a list of %s, or a mapping of them to actions", strings.Join(Roles, ", "))
		}
		list = nil
		for _, it := range items {
			r, _ := it.(string)
			if !slices.Contains(Roles, r) {
				return nil, nil, fmt.Errorf("role %v is not one of %s", it, strings.Join(Roles, ", "))
			}
			list = append(list, r)
		}
		if isMap {
			perRole = map[string]Action{}
		}
		for _, r := range sortedNames(byRole) {
			if !slices.Contains(Roles, r) {
				return nil, nil, fmt.Errorf("role %v is not one of %s", r, strings.Join(Roles, ", "))
			}
			a, _ := byRole[r].(string)
			if !slices.Contains(valid, Action(a)) {
				return nil, nil, fmt.Errorf("roles.%s: action %v is not one of %s", r, byRole[r], joinActions(valid))
			}
			list, perRole[r] = append(list, r), Action(a)
		}
	}
	if list == nil {
		list = Roles
	}
	out := map[string]bool{}
	for _, r := range list {
		out[r] = true
	}
	return out, perRole, nil
}

func sortedNames(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// reads reports whether g reads content of role, typed (where empty)
// or in an attachment.
func (g Guard) reads(role, where string) bool {
	return g.roles[role] && (!g.read || role == RoleTool || where != "")
}

// forRole is g as it acts on content of role.
func (g Guard) forRole(role string) Guard {
	if a, ok := g.perRole[role]; ok {
		g.Action = a
	}
	return g
}

// actions are a spec's actions, plus redact where it can mask.
func actions(spec Spec) []Action { return spec.ValidActions() }

// ValidActions are the actions the guard accepts: its own, and redact
// wherever it can mask.
func (spec Spec) ValidActions() []Action {
	if slices.Contains(spec.Actions, Mask) {
		return append(slices.Clone(spec.Actions), Redact)
	}
	return spec.Actions
}

func joinActions(as []Action) string {
	s := make([]string, len(as))
	for i, a := range as {
		s[i] = string(a)
	}
	return strings.Join(s, ", ")
}

// Guards lists the active guards, in the order they run.
func (s *Set) Guards() []Guard {
	if s == nil {
		return nil
	}
	return s.guards
}

// Content reports whether some guard reads content; without one only
// the request guards (ip_allowlist, time_window) run, and a caller
// needn't read a body to inspect it.
func (s *Set) Content() bool { return s != nil && s.content }
