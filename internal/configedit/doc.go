// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// Doc is a YAML file opened for changes by path. Comments, ${ENV}
// references, key order and — through restore — blank lines and the
// alignment of unchanged lines stay as they were: only what a change
// touches is written differently.
type Doc struct {
	orig []byte
	root *yaml.Node // the document node
	// prefix is a file of comments only, which the parser drops: it is
	// kept verbatim above whatever is added.
	prefix []byte
}

// Parse opens raw; an empty text is an empty mapping.
func Parse(raw []byte) (*Doc, error) {
	d := &Doc{orig: raw, root: &yaml.Node{}}
	if err := yaml.Unmarshal(raw, d.root); err != nil {
		return nil, err
	}
	if d.root.Kind == 0 || len(d.root.Content) == 0 { // empty, or comments only
		d.orig = nil
		if onlyComments(raw) {
			d.prefix = raw
		}
		d.root = &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	if top := d.root.Content[0]; top.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("the file must be a mapping (key: value), not a %s", kind(top))
	}
	return d, nil
}

// Get returns the node at path, or nil.
func (d *Doc) Get(path ...string) *yaml.Node {
	n := d.root.Content[0]
	for _, k := range path {
		if n.Kind != yaml.MappingNode {
			return nil
		}
		_, v := lookup(n, k)
		if v == nil {
			return nil
		}
		n = v
	}
	return n
}

// Set puts value at path, creating the mappings on the way. Comments of
// a replaced node stay with it.
func (d *Doc) Set(value any, path ...string) error {
	var n yaml.Node
	if err := n.Encode(value); err != nil {
		return err
	}
	return d.SetNode(&n, path...)
}

// SetNode puts a node at path.
func (d *Doc) SetNode(value *yaml.Node, path ...string) error {
	if len(path) == 0 {
		return errors.New("configedit: empty path")
	}
	for _, k := range path {
		if k == "" || strings.ContainsFunc(k, unicode.IsControl) {
			return fmt.Errorf("%q is not a valid key", k)
		}
	}
	parent := d.root.Content[0]
	for i, k := range path[:len(path)-1] {
		_, v := lookup(parent, k)
		switch {
		case v == nil:
			v = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			parent.Content = append(parent.Content, scalar(k), v)
		case v.Kind == yaml.ScalarNode && v.Tag == "!!null":
			v.Kind, v.Tag, v.Value = yaml.MappingNode, "!!map", ""
		case v.Kind != yaml.MappingNode:
			return fmt.Errorf("%s is a %s, not a mapping", strings.Join(path[:i+1], "."), kind(v))
		}
		parent = v
	}
	key := path[len(path)-1]
	if _, old := lookup(parent, key); old != nil {
		head, line, foot := old.HeadComment, old.LineComment, old.FootComment
		*old = *value
		old.HeadComment, old.LineComment, old.FootComment = or(value.HeadComment, head), or(value.LineComment, line), or(value.FootComment, foot)
		return nil
	}
	parent.Content = append(parent.Content, scalar(key), value)
	return nil
}

// Delete removes the key at path; it reports whether there was one.
func (d *Doc) Delete(path ...string) bool {
	if len(path) == 0 {
		return false
	}
	parent := d.Get(path[:len(path)-1]...)
	if parent == nil || parent.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(parent.Content); i += 2 {
		if parent.Content[i].Value == path[len(path)-1] {
			parent.Content = append(parent.Content[:i], parent.Content[i+2:]...)
			return true
		}
	}
	return false
}

// Bytes renders the document, keeping the original's layout where the
// content didn't change.
func (d *Doc) Bytes() ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(d.root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	out := b.Bytes()
	if string(out) == "{}\n" {
		out = nil
	}
	if d.prefix != nil {
		if len(out) == 0 {
			return d.prefix, nil
		}
		p := strings.TrimRight(string(d.prefix), "\n")
		if strings.TrimSpace(p) == "" {
			return out, nil
		}
		return []byte(p + "\n\n" + string(out)), nil
	}
	return restore(d.orig, out), nil
}

// onlyComments reports whether every line is blank or a # comment.
func onlyComments(raw []byte) bool {
	for _, l := range Lines(raw) {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			return false
		}
	}
	return true
}

func lookup(m *yaml.Node, key string) (k, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

// scalar is a key node. "<<" would be read back as a merge key, so it
// is quoted; the encoder quotes everything else that needs it.
func scalar(s string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
	if s == "<<" {
		n.Style = yaml.DoubleQuotedStyle
	}
	return n
}

func kind(n *yaml.Node) string {
	switch n.Kind {
	case yaml.SequenceNode:
		return "list"
	case yaml.MappingNode:
		return "mapping"
	}
	return "value"
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
