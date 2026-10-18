// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package extract_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	. "github.com/promptgate-ai/promptgate/internal/guard/extract"
	. "github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

func TestFormats(t *testing.T) {
	l := DefaultLimits
	for _, c := range []struct {
		name   string
		in     []byte
		format Format
		want   []string
	}{
		{"text", []byte("Hallo Welt — Project Falcon"), Text, []string{"Project Falcon"}},
		{"pdf", MakePDF("First page Project Falcon", "Second (page) text"), PDF, []string{"Project Falcon", "Second (page) text"}},
		{"docx", MakeDOCX("Intro", "Project Falcon plan"), DOCX, []string{"Intro\n", "Project Falcon plan", "footer text"}},
		{"xlsx", MakeXLSX([]string{"Name", "Project Falcon"}, "inline cell"), XLSX, []string{"Project Falcon", "inline cell", "4111111111111111"}},
		{"pptx", MakePPTX("slide one", "slide two", "a", "b", "c", "d", "e", "f", "g", "slide ten"), PPTX, []string{"slide one\nslide two\na"}},
	} {
		text, f, err := l.Text(c.in)
		if err != nil || f != c.format {
			t.Errorf("%s: format %s err %v", c.name, f, err)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: %q missing in %q", c.name, w, text)
			}
		}
	}
	// Natural order: slide10 after slide9.
	text, _, _ := l.Text(MakePPTX("1", "2", "3", "4", "5", "6", "7", "8", "9", "ten"))
	if !strings.HasSuffix(strings.TrimSpace(text), "ten") {
		t.Errorf("slide order: %q", text)
	}
}

func TestUnreadable(t *testing.T) {
	l := DefaultLimits
	for name, in := range map[string][]byte{
		"png":     []byte("\x89PNG\r\n\x1a\nrest"),
		"jpeg":    []byte("\xff\xd8\xff\xe0rest"),
		"gif":     []byte("GIF89a"),
		"webp":    []byte("RIFF\x00\x00\x00\x00WEBPVP8 "),
		"heic":    []byte("\x00\x00\x00\x18ftypheic\x00\x00"),
		"wav":     []byte("RIFF\x00\x00\x00\x00WAVEfmt "),
		"mp3":     []byte("ID3\x03"),
		"binary":  {0x00, 0x01, 0x02, 0xff},
		"zip":     MakeZip("a.txt", "x"),
		"badzip":  []byte("PK\x03\x04garbage"),
		"badpdf":  []byte("%PDF-1.4 garbage"),
		"scanned": MakePDF(""),
	} {
		if _, f, err := l.Text(in); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: format %s err %v", name, f, err)
		}
	}
	if f := Sniff([]byte("\x89PNG")); f != Image {
		t.Errorf("png sniffed as %s", f)
	}
}

func TestLimits(t *testing.T) {
	small := Limits{MaxText: 10, MaxUnpacked: 1 << 20, MaxPages: 1, Timeout: time.Second}
	if text, _, _ := small.Text([]byte("ünïcödé text longer than ten")); len(text) > 10 || !strings.HasPrefix("ünïcödé text", text) {
		t.Errorf("text cap: %q", text)
	}
	if text, _, _ := small.Text(MakePDF("page one", "page two")); strings.Contains(text, "two") {
		t.Errorf("page cap: %q", text)
	}
	// A document that unpacks beyond the limit is refused.
	bomb := MakeDOCX(strings.Repeat("a", 4096))
	if _, _, err := (Limits{MaxText: 1 << 20, MaxUnpacked: 1024, MaxPages: 1, Timeout: time.Second}).Text(bomb); !errors.Is(err, ErrTooBig) {
		t.Errorf("unpack limit: %v", err)
	}
	// Long UTF-8 text whose 8 KiB boundary splits a rune is still text.
	if f := Sniff([]byte(strings.Repeat("ä", 5000))); f != Text {
		t.Errorf("split rune: %s", f)
	}
}

func TestPDFTimeout(t *testing.T) {
	l := Limits{MaxText: 1 << 20, MaxUnpacked: 1 << 20, MaxPages: 100, Timeout: time.Nanosecond}
	if _, _, err := l.Text(MakePDF("x")); !errors.Is(err, ErrTimeout) {
		t.Errorf("timeout: %v", err)
	}
}
