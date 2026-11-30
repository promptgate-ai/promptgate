// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestModelCheck(t *testing.T) {
	dir := t.TempDir()
	var empty bytes.Buffer // a GGUF v3 file without tensors or metadata
	empty.WriteString("GGUF")
	for _, v := range []any{uint32(3), uint64(0), uint64(0)} {
		_ = binary.Write(&empty, binary.LittleEndian, v)
	}
	clean, bad, notGGUF := filepath.Join(dir, "clean.gguf"), filepath.Join(dir, "bad.gguf"), filepath.Join(dir, "notes.txt")
	_ = os.WriteFile(clean, empty.Bytes(), 0o600)
	_ = os.WriteFile(bad, append(append(empty.Bytes(), make([]byte, 8)...), append([]byte("MZ"), make([]byte, 100)...)...), 0o600)
	_ = os.WriteFile(notGGUF, []byte("hello"), 0o600)

	h := newHarness(t, nil)
	if code := h.run("model", "check", clean); code != 0 || !strings.Contains(h.out.String(), "nothing found (GGUF v3, 0 tensors)") {
		t.Errorf("clean: %d %s %s", code, h.out, h.err)
	}
	if code := h.run("model", "check", clean, bad); code != 1 || !strings.Contains(h.out.String(), "trailing_data") ||
		!strings.Contains(h.out.String(), "a Windows executable (MZ)") || strings.Contains(h.err.String(), "exit status") {
		t.Errorf("bad: %d %s %s", code, h.out, h.err)
	}
	if code := h.run("model", "check", "--json", bad); code != 1 || !strings.Contains(h.out.String(), `"kind":"trailing_data"`) {
		t.Errorf("json: %d %s", code, h.out)
	}
	if code := h.run("model", "check", bad, notGGUF); code != 2 || !strings.Contains(h.err.String(), "not a GGUF file") {
		t.Errorf("not GGUF: %d %s", code, h.err)
	}
}
