// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package extract turns attachments into text for guardrails: plain
// text formats, Office documents (docx, xlsx, pptx) and PDFs with a text
// layer. Formats are recognised by their content, not by what the
// client claims. Everything runs in-process with limits on input size,
// decompressed size and extracted text, so a crafted file can't exhaust
// memory.
package extract

import (
	"bytes"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Format names what an attachment is.
type Format string

// Formats.
const (
	Text    Format = "text"
	PDF     Format = "pdf"
	DOCX    Format = "docx"
	XLSX    Format = "xlsx"
	PPTX    Format = "pptx"
	Image   Format = "image"
	Audio   Format = "audio"
	Unknown Format = "file"
)

// Limits bound extraction.
type Limits struct {
	MaxText     int           // bytes of text returned
	MaxUnpacked int64         // bytes decompressed from Office archives
	MaxPages    int           // PDF pages read
	Timeout     time.Duration // per PDF
}

// DefaultLimits suit documents sent to a model.
var DefaultLimits = Limits{MaxText: 4 << 20, MaxUnpacked: 64 << 20, MaxPages: 2000, Timeout: 5 * time.Second}

// ErrUnreadable means the attachment holds no text PromptGate can read:
// an image, a scanned or encrypted PDF, an unknown format.
var ErrUnreadable = errors.New("attachment cannot be inspected")

// Sniff recognises a format by its first bytes.
func Sniff(b []byte) Format {
	switch {
	case bytes.HasPrefix(b, []byte("%PDF-")):
		return PDF
	case bytes.HasPrefix(b, []byte("PK\x03\x04")):
		return officeFormat(b)
	case bytes.HasPrefix(b, []byte("\x89PNG")), bytes.HasPrefix(b, []byte("\xff\xd8\xff")),
		bytes.HasPrefix(b, []byte("GIF8")), len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP",
		len(b) > 12 && string(b[4:8]) == "ftyp" && (string(b[8:12]) == "heic" || string(b[8:12]) == "avif"):
		return Image
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE", bytes.HasPrefix(b, []byte("ID3")),
		bytes.HasPrefix(b, []byte("OggS")), bytes.HasPrefix(b, []byte("fLaC")):
		return Audio
	case isText(b):
		return Text
	}
	return Unknown
}

// isText accepts valid UTF-8 without NUL bytes (judged on the start).
func isText(b []byte) bool {
	head := b
	if len(head) > 8192 {
		head = head[:8192]
		for i := 0; i < 3 && !utf8.Valid(head); i++ {
			head = head[:len(head)-1] // a rune cut at the boundary
		}
	}
	return utf8.Valid(head) && bytes.IndexByte(head, 0) < 0
}

// Text extracts the text of an attachment.
func (l Limits) Text(b []byte) (string, Format, error) {
	f := Sniff(b)
	var (
		s   string
		err error
	)
	switch f {
	case Text:
		s = string(b)
	case PDF:
		s, err = l.pdf(b)
	case DOCX, XLSX, PPTX:
		s, err = l.office(b, f)
	default:
		return "", f, ErrUnreadable
	}
	if err != nil {
		return "", f, err
	}
	if len(s) > l.MaxText {
		s = strings.ToValidUTF8(s[:l.MaxText], "")
	}
	return s, f, nil
}
