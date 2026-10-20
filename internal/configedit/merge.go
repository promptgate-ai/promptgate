// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"errors"
	"reflect"

	"go.yaml.in/yaml/v3"
)

// Merge makes the mapping at path hold exactly the keys of m: a value
// that means the same as before keeps its node — formatting and
// comments included — a changed one is replaced, a missing one removed
// and a new one appended. An empty path is the whole document.
func (d *Doc) Merge(m *yaml.Node, path ...string) error {
	if m.Kind != yaml.MappingNode {
		return errors.New("configedit: merge needs a mapping")
	}
	target := d.root.Content[0]
	if len(path) > 0 {
		target = d.Get(path...)
		if target == nil || target.Kind != yaml.MappingNode {
			return d.SetNode(m, path...)
		}
	}
	want := map[string]*yaml.Node{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		want[m.Content[i].Value] = m.Content[i+1]
	}
	kept := target.Content[:0:0]
	for i := 0; i+1 < len(target.Content); i += 2 {
		k, v := target.Content[i], target.Content[i+1]
		nv, ok := want[k.Value]
		if !ok {
			continue // removed
		}
		if !Same(v, nv) {
			head, line := v.HeadComment, v.LineComment
			*v = *nv
			v.HeadComment, v.LineComment = or(nv.HeadComment, head), or(nv.LineComment, line)
		}
		kept = append(kept, k, v)
		delete(want, k.Value)
	}
	for i := 0; i+1 < len(m.Content); i += 2 { // new keys, in m's order
		if _, add := want[m.Content[i].Value]; add {
			kept = append(kept, scalar(m.Content[i].Value), m.Content[i+1])
		}
	}
	target.Content = kept
	return nil
}

// Same reports whether two nodes hold the same data, however written.
func Same(a, b *yaml.Node) bool {
	var x, y any
	if a.Decode(&x) != nil || b.Decode(&y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

// Node encodes v as a YAML node.
func Node(v any) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	return &n, nil
}
