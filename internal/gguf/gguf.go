// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package gguf reads the header of a GGUF model file — metadata and
// tensor table — without loading the model, to tell whether the file
// carries more than a model: data after the last tensor, or chat
// templates that make the model write commands.
package gguf

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrNotGGUF: the file doesn't start like a GGUF file.
var ErrNotGGUF = errors.New("not a GGUF file")

// Header is what the file declares about itself.
type Header struct {
	Version   uint32
	Alignment uint64
	Strings   map[string]string // string metadata (arrays skipped)
	Tensors   []Tensor
	HeaderEnd int64 // where the tensor table ends
	DataStart int64 // where tensor data begins: HeaderEnd, aligned
}

// Tensor is one entry of the tensor table.
type Tensor struct {
	Name   string
	Dims   []uint64
	Type   uint32
	Offset uint64 // from DataStart
}

// Value types of metadata (gguf.md).
const (
	tUint8 = iota
	tInt8
	tUint16
	tInt16
	tUint32
	tInt32
	tFloat32
	tBool
	tString
	tArray
	tUint64
	tInt64
	tFloat64
)

// Limits that keep a hostile header from exhausting memory.
const (
	maxString  = 16 << 20
	maxItems   = 1 << 24
	maxTensors = 1 << 20
	maxDims    = 8
)

type reader struct {
	r   *bufio.Reader
	pos int64
}

func (r *reader) read(n int) ([]byte, error) {
	b := make([]byte, n)
	_, err := io.ReadFull(r.r, b)
	r.pos += int64(n)
	return b, err
}

func (r *reader) u32() (uint32, error) {
	b, err := r.read(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

func (r *reader) u64() (uint64, error) {
	b, err := r.read(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

func (r *reader) str() (string, error) {
	n, err := r.u64()
	if err != nil {
		return "", err
	}
	if n > maxString {
		return "", fmt.Errorf("a string of %d bytes at offset %d", n, r.pos)
	}
	b, err := r.read(int(n))
	return string(b), err
}

func (r *reader) skip(n int64) error {
	d, err := r.r.Discard(int(n))
	r.pos += int64(d)
	return err
}

// size of a fixed-width value type; 0 for strings and arrays.
var widths = map[uint32]int64{tUint8: 1, tInt8: 1, tBool: 1, tUint16: 2, tInt16: 2, tUint32: 4, tInt32: 4,
	tFloat32: 4, tUint64: 8, tInt64: 8, tFloat64: 8}

// value reads one metadata value; strings come back, the rest is read
// past (alignment as the one number needed).
func (r *reader) value(typ uint32) (s string, num uint64, err error) {
	switch {
	case typ == tString:
		s, err = r.str()
		return s, 0, err
	case typ == tArray:
		elem, err := r.u32()
		if err != nil {
			return "", 0, err
		}
		n, err := r.u64()
		if err != nil {
			return "", 0, err
		}
		if n > maxItems {
			return "", 0, fmt.Errorf("an array of %d items at offset %d", n, r.pos)
		}
		if w := widths[elem]; w > 0 {
			return "", 0, r.skip(w * int64(n))
		}
		for range n {
			if _, _, err := r.value(elem); err != nil {
				return "", 0, err
			}
		}
		return "", 0, nil
	case widths[typ] > 0:
		b, err := r.read(int(widths[typ]))
		if err != nil {
			return "", 0, err
		}
		for i := len(b) - 1; i >= 0; i-- {
			num = num<<8 | uint64(b[i])
		}
		return "", num, nil
	}
	return "", 0, fmt.Errorf("unknown metadata type %d at offset %d", typ, r.pos)
}

// Read parses the header from rd.
func Read(rd io.Reader) (*Header, error) {
	r := &reader{r: bufio.NewReaderSize(rd, 1<<20)}
	magic, err := r.read(4)
	if err != nil || string(magic) != "GGUF" {
		return nil, ErrNotGGUF
	}
	h := &Header{Alignment: 32, Strings: map[string]string{}}
	if h.Version, err = r.u32(); err != nil {
		return nil, err
	}
	if h.Version < 2 {
		return nil, fmt.Errorf("GGUF version %d isn't supported (2 and later are)", h.Version)
	}
	nt, err := r.u64()
	if err != nil {
		return nil, err
	}
	nkv, err := r.u64()
	if err != nil {
		return nil, err
	}
	if nt > maxTensors || nkv > maxItems {
		return nil, fmt.Errorf("the header declares %d tensors and %d metadata entries", nt, nkv)
	}
	for range nkv {
		key, err := r.str()
		if err != nil {
			return nil, err
		}
		typ, err := r.u32()
		if err != nil {
			return nil, err
		}
		s, num, err := r.value(typ)
		if err != nil {
			return nil, fmt.Errorf("metadata %s: %w", key, err)
		}
		if typ == tString {
			h.Strings[key] = s
		}
		if key == "general.alignment" && num > 0 {
			h.Alignment = num
		}
	}
	for range nt {
		var t Tensor
		if t.Name, err = r.str(); err != nil {
			return nil, err
		}
		nd, err := r.u32()
		if err != nil {
			return nil, err
		}
		if nd > maxDims {
			return nil, fmt.Errorf("tensor %s has %d dimensions", t.Name, nd)
		}
		for range nd {
			d, err := r.u64()
			if err != nil {
				return nil, err
			}
			t.Dims = append(t.Dims, d)
		}
		if t.Type, err = r.u32(); err != nil {
			return nil, err
		}
		if t.Offset, err = r.u64(); err != nil {
			return nil, err
		}
		h.Tensors = append(h.Tensors, t)
	}
	h.HeaderEnd, h.DataStart = r.pos, align(r.pos, int64(h.Alignment))
	return h, nil
}

func align(n, to int64) int64 {
	if to <= 0 {
		return n
	}
	return (n + to - 1) / to * to
}

// Templates are the chat templates in the metadata.
func (h *Header) Templates() map[string]string {
	out := map[string]string{}
	for k, v := range h.Strings {
		if k == "tokenizer.chat_template" || strings.HasPrefix(k, "tokenizer.chat_template.") {
			out[k] = v
		}
	}
	return out
}
