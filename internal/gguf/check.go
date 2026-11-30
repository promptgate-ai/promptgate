// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gguf

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/cmdscan"
)

// Finding is one thing a model file shouldn't carry.
type Finding struct {
	Where  string `json:"where"`  // "end of file" or a metadata key
	Kind   string `json:"kind"`   // trailing_data, a cmdscan kind, url, base64
	Detail string `json:"detail"` // what was found
}

// Report is the result of checking one file.
type Report struct {
	Version   uint32    `json:"version"`
	Tensors   int       `json:"tensors"`
	Size      int64     `json:"size"`
	ModelEnd  int64     `json:"model_end,omitzero"` // where the last tensor's data ends; 0 when unknown
	Unchecked string    `json:"unchecked,omitzero"` // why the end of the file couldn't be checked
	Findings  []Finding `json:"findings"`
}

var (
	urlRe    = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s"'<>{}|\\]+`)
	base64Re = regexp.MustCompile(`[A-Za-z0-9+/]{100,}={0,2}`)
)

// Check reads the header of the file at f (size bytes), works out where
// the model ends, and looks at what follows it and at the templates.
func Check(f io.ReaderAt, size int64) (*Report, error) {
	h, err := Read(io.NewSectionReader(f, 0, size))
	if err != nil {
		return nil, err
	}
	rep := &Report{Version: h.Version, Tensors: len(h.Tensors), Size: size, Findings: []Finding{}}
	rep.checkEnd(f, h)
	templates := h.Templates()
	for _, key := range slices.Sorted(func(yield func(string) bool) {
		for k := range h.Strings {
			if !yield(k) {
				return
			}
		}
	}) {
		_, template := templates[key]
		rep.checkString(key, h.Strings[key], template)
	}
	return rep, nil
}

func (rep *Report) checkEnd(f io.ReaderAt, h *Header) {
	var end uint64
	for _, t := range h.Tensors {
		n, ok := t.bytes()
		if !ok {
			rep.Unchecked = fmt.Sprintf("tensor %s has type %d, whose size isn't known here", t.Name, t.Type)
			return
		}
		end = max(end, t.Offset+n)
	}
	modelEnd := h.DataStart + int64(end)
	if len(h.Tensors) == 0 {
		modelEnd = h.HeaderEnd // no data section to pad to
	}
	if modelEnd > rep.Size {
		rep.Findings = append(rep.Findings, Finding{"end of file", "truncated",
			fmt.Sprintf("the tensors need %d bytes, the file has %d — incomplete or damaged", modelEnd, rep.Size)})
		return
	}
	rep.ModelEnd = modelEnd
	// Writers pad the last tensor to the alignment; more than that is
	// something else.
	if extra := rep.Size - align(modelEnd, int64(h.Alignment)); extra > 0 {
		head := make([]byte, 16)
		n, _ := f.ReadAt(head, align(modelEnd, int64(h.Alignment)))
		rep.Findings = append(rep.Findings, Finding{"end of file", "trailing_data",
			fmt.Sprintf("%s after the model's last tensor: %s", sizeText(extra), sniff(head[:n]))})
	}
}

// sniff names what data starts with.
func sniff(b []byte) string {
	for _, m := range []struct{ magic, name string }{
		{"MZ", "a Windows executable (MZ)"}, {"\x7fELF", "a Linux executable (ELF)"},
		{"\xcf\xfa\xed\xfe", "a macOS executable (Mach-O)"}, {"\xca\xfe\xba\xbe", "a macOS executable (Mach-O universal)"},
		{"PK\x03\x04", "a ZIP archive"}, {"\x1f\x8b", "gzip data"}, {"7z\xbc\xaf\x27\x1c", "a 7-Zip archive"},
		{"Rar!", "a RAR archive"}, {"#!", "a script"}, {"GGUF", "another GGUF file"},
	} {
		if bytes.HasPrefix(b, []byte(m.magic)) {
			return m.name
		}
	}
	if bytes.Count(b, []byte{0}) == len(b) {
		return "zeros"
	}
	return "unknown data"
}

func (rep *Report) checkString(key, s string, template bool) {
	for _, f := range cmdscan.Scan(s) {
		rep.Findings = append(rep.Findings, Finding{key, f.Kind, f.Match})
	}
	if !template {
		return // URLs belong in general.url and friends
	}
	if u := urlRe.FindString(s); u != "" {
		rep.Findings = append(rep.Findings, Finding{key, "url", "a chat template with a URL: " + u})
	}
	if b := base64Re.FindString(s); b != "" {
		rep.Findings = append(rep.Findings, Finding{key, "base64", fmt.Sprintf("a chat template with %d characters of base64: %s…", len(b), b[:40])})
	}
	if strings.Count(s, "\\u00") > 20 {
		rep.Findings = append(rep.Findings, Finding{key, "escaped", "a chat template full of escaped characters — often hiding text"})
	}
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.2f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}
