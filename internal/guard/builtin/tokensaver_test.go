// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

func TestStripANSI(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ttext\r\nok":        "plain\ttext\r\nok",
		"\x1b[1;32mPASS\x1b[0m ok": "PASS ok",
		"\x1b]0;title\x07x \x1b]8;;http://a\x1b\\link\x1b]8;;\x1b\\": "x link",
		"\x1bPdcs\x1b\\y\x1b(Bz\x1b":                                 "yz",
		"\x1b[12;":                                                   "",
		"\x1b[1\x01m":                                                "m",
		"10%\r50%\r100%\ndone\r":                                     "100%\ndone",
		"a\r\r\nb":                                                   "a\r\nb",
		"bo\bbold u\bü\b_\n\bx":                                      "bbold _\nx",
		"bell\x07 del\x7f nul\x00":                                   "bell del nul",
	} {
		if got := stripANSI(in); got != want {
			t.Errorf("stripANSI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSqueeze(t *testing.T) {
	for in, want := range map[string]string{
		"no change\n\nhere":         "no change\n\nhere",
		"a  \nb\t\n\n\n\n \n\nc   ": "a\nb\n\nc",
		"crlf\r\nline \r\n":         "crlf\nline\n",
		"lone\rcr\n\n\n":            "lone\rcr\n\n",
	} {
		if got := squeeze(in); got != want {
			t.Errorf("squeeze(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTruncate(t *testing.T) {
	lines := strings.Repeat("line of output\n", 100) // 1500 bytes
	got := truncate(lines, 600, 300)
	if !strings.HasPrefix(got, lines[:600-600%15]) || !strings.HasSuffix(got, "line of output\n") ||
		!strings.Contains(got, "\n[… ") || strings.Contains(got, "\n\n[… ") || len(got) > 1000 {
		t.Errorf("lines: %d %q", len(got), got[550:700])
	}
	head, tail, _ := strings.Cut(got, "[… ")
	if !strings.HasSuffix(head, "output\n") || !strings.HasPrefix(tail[strings.Index(tail, "\n")+1:], "line") {
		t.Errorf("cuts not at line ends: %q … %q", head[len(head)-20:], tail[:60])
	}
	// No newline near: cut inside the line, never inside a rune.
	runes := strings.Repeat("ä", 500)
	if got := truncate(runes, 301, 101); !strings.HasPrefix(got, strings.Repeat("ä", 150)+"\n") || !strings.HasSuffix(got, "\n"+strings.Repeat("ä", 50)) {
		t.Errorf("runes: %q", got)
	}
	if truncate("short", 2, 2) != "short" { // the note would be longer
		t.Error("growing truncation")
	}
}

func TestTokenSaverSettings(t *testing.T) {
	bad := map[string]map[string]any{
		"must not be negative":           {"truncate_bytes": -1},
		"need truncate_bytes":            {"head_bytes": 10},
		"must not exceed truncate_bytes": {"truncate_bytes": 100, "head_bytes": 80, "tail_bytes": 30},
		"every rule is off":              {"strip_ansi": false, "squeeze": false, "dedupe_min_bytes": 0},
		"field max not found":            {"max": 1},
	}
	for want, s := range bad {
		if _, err := newTokenSaver(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	impl, _ := newTokenSaver(map[string]any{"truncate_bytes": 1000})
	if ts := impl.(*tokenSaver); ts.HeadBytes != 750 || ts.TailBytes != 250 || ts.dedupe != 1024 || !ts.ansi || !ts.squeeze {
		t.Errorf("defaults: %+v", ts)
	}
	if _, err := guard.Build(config.GuardRules{"token_saver": {"action": "mask"}}); err == nil {
		t.Error("token_saver can't mask")
	}
}

// toolChat is a request with tool results in OpenAI and Anthropic shape.
func toolChat(results ...string) string {
	var msgs []any
	for i, r := range results {
		if i%2 == 0 {
			msgs = append(msgs, map[string]any{"role": "tool", "tool_call_id": "c", "content": r})
		} else {
			msgs = append(msgs, map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "t", "content": r}}})
		}
	}
	msgs = append(msgs, map[string]any{"role": "user", "content": "\x1b[1mkeep\x1b[0m   \n\n\n\nuser text"})
	b, _ := json.Marshal(map[string]any{"model": "m", "messages": msgs})
	return string(b)
}

func TestTokenSaverGuard(t *testing.T) {
	big := strings.Repeat("go test ./... ok\n", 200) // 3400 bytes
	body := toolChat("\x1b[32m"+big+"\x1b[0m", big, "small \n\n\n\nout", big)
	res := inspect(t, config.GuardRules{"token_saver": {"truncate_bytes": 2000}}, body)
	var got struct {
		Messages []struct {
			Content any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(res.Body, &got); err != nil || !res.Rewritten {
		t.Fatalf("%v %s", err, res.Body)
	}
	first := got.Messages[0].Content.(string)
	block := func(i int) any { return got.Messages[i].Content.([]any)[0].(map[string]any)["content"] }
	dup := block(1)
	if !strings.Contains(first, "bytes of output omitted") || strings.Contains(first, "\x1b") || len(first) > 2100 ||
		dup != dupNote || got.Messages[2].Content != "small\n\nout" || block(3) != dupNote {
		t.Errorf("tool results: %q / %v / %q / %v", first[:80], dup, got.Messages[2].Content, block(3))
	}
	// User content isn't a tool result: untouched by default.
	if got.Messages[4].Content != "\x1b[1mkeep\x1b[0m   \n\n\n\nuser text" {
		t.Errorf("user content changed: %q", got.Messages[4].Content)
	}
	sum := res.Summary()
	for _, want := range []string{"token_saver: trimmed ansi (9 B)", "token_saver: trimmed duplicate×2 (", "token_saver: trimmed truncate (", "token_saver: trimmed whitespace (3 B)"} {
		if !strings.Contains(sum, want) {
			t.Errorf("summary %q misses %q", sum, want)
		}
	}
	if res.Saved < len(big) || res.DrySaved != 0 {
		t.Errorf("saved %d, dry %d", res.Saved, res.DrySaved)
	}
	// The dry run changes nothing and reports what it would have saved.
	dry := inspect(t, config.GuardRules{"token_saver": {"action": "log", "truncate_bytes": 2000}}, body)
	if dry.Rewritten || string(dry.Body) != body || dry.DrySaved != res.Saved || dry.Saved != 0 ||
		!strings.Contains(dry.Summary(), "token_saver: logged duplicate×2") {
		t.Errorf("dry run: %v %d/%d %s", dry.Rewritten, dry.DrySaved, res.Saved, dry.Summary())
	}
	// Size checks count what reaches the model: the trimmed text.
	length := inspect(t, config.GuardRules{"token_saver": {"roles": []any{"tool", "user"}}, "length": {"max_chars": 30}},
		toolChat("x \n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\n\ny"))
	if length.Blocked != nil {
		t.Errorf("length counts trimmed text: %+v", length)
	}
}

func BenchmarkTokenSaver(b *testing.B) {
	body := []byte(toolChat(strings.Repeat("\x1b[32mPASS\x1b[0m ok  \n", 5000), strings.Repeat("plain output line\n", 5000)))
	benchRulesInspect(b, config.GuardRules{"token_saver": {"truncate_bytes": 16384}}, body)
}
