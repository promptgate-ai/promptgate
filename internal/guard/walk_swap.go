// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import "github.com/promptgate-ai/promptgate/internal/llm"

// Swap is what an attachment callback puts in place of a file: a new
// value for the file's string, or a JSON object for a block around it —
// Up objects above the one holding the file (0: that object).
type Swap struct {
	Value string
	Block []byte
	Up    int
}

// frame is an open object: where it starts in doc, the length out has
// (or would have) at that point, and the block to put in its place.
type frame struct {
	start, mark int
	block       []byte
}

func (w *walker) attachment(a Attachment) error {
	start := w.i
	end, err := w.stringEnd()
	if err != nil {
		return err
	}
	if a.Value, err = unquote(w.doc[start:end]); err != nil {
		return err
	}
	sw, ok := w.att(a)
	switch {
	case !ok:
	case sw.Block != nil && sw.Up < len(w.frames):
		w.frames[len(w.frames)-1-sw.Up].block = sw.Block
	case sw.Block == nil:
		w.replace(start, end, sw.Value)
	}
	return nil
}

// replace swaps the string literal at doc[start:end] for repl.
func (w *walker) replace(start, end int, repl string) {
	if w.out == nil {
		w.out = make([]byte, 0, len(w.doc)+64)
	}
	w.out = append(w.out, w.doc[w.last:start]...)
	w.out = llm.AppendJSONString(w.out, repl)
	w.last = end
}

// swapObject puts f's block in place of the object that just closed,
// dropping what was replaced inside it.
func (w *walker) swapObject(f frame) {
	if w.out == nil {
		w.out = make([]byte, 0, len(w.doc)+64)
	}
	if w.last <= f.start {
		w.out = append(w.out, w.doc[w.last:f.start]...)
	} else {
		w.out = w.out[:f.mark]
	}
	w.out = append(w.out, f.block...)
	w.last = w.i
}
