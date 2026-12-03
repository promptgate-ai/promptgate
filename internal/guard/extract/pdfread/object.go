// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package pdfread reads the text of PDF files: what every page shows,
// and what it hides (white, tiny, invisible or off-page text), within
// limits on time, memory and work. It doesn't render, fill forms or
// read images; encrypted files are refused.
package pdfread

import (
	"errors"
	"strconv"
)

// Object is a PDF value: nil (null), bool, int64, float64, Name,
// String, Array, Dict, Ref or *Stream.
type Object any

// Name is a PDF name, without the slash.
type Name string

// String is a PDF string's bytes, escapes resolved.
type String []byte

// Array is a PDF array.
type Array []Object

// Dict is a PDF dictionary.
type Dict map[Name]Object

// Ref points to an indirect object.
type Ref struct {
	Num, Gen int64
}

// Stream is a dictionary with data; Raw is the data as stored, before
// its filters.
type Stream struct {
	Dict Dict
	Raw  []byte
}

// Errors.
var (
	ErrNotPDF    = errors.New("pdfread: not a PDF")
	ErrEncrypted = errors.New("pdfread: encrypted")
	ErrLimit     = errors.New("pdfread: over a limit")
	ErrSyntax    = errors.New("pdfread: malformed")
)

func (r Ref) String() string {
	return strconv.FormatInt(r.Num, 10) + " " + strconv.FormatInt(r.Gen, 10) + " R"
}

// num reads an int or float object as float64.
func num(o Object) (float64, bool) {
	switch v := o.(type) {
	case int64:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

// integer reads an int object; a float with no fraction counts too.
func integer(o Object) (int64, bool) {
	switch v := o.(type) {
	case int64:
		return v, true
	case float64:
		if v == float64(int64(v)) {
			return int64(v), true
		}
	}
	return 0, false
}
