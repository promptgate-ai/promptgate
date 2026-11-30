// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cmdscan

import "strings"

// suspectWords are words the commands start with: an answer holding one
// is worth a closer look before it goes out.
var suspectWords = map[string]bool{"powershell": true, "pwsh": true, "iex": true, "curl": true, "wget": true,
	"bash": true, "zsh": true, "certutil": true, "bitsadmin": true, "mshta": true, "regsvr32": true,
	"rundll32": true, "base64": true, "frombase64string": true, "chmod": true, "schtasks": true,
	"launchctl": true, "crontab": true, "writeallbytes": true, "socat": true, "ncat": true, "nc": true}

// suspectParts are the rest, found anywhere in the text.
var suspectParts = []string{"invoke-", "cmd.exe", "-mppreference", "start-process", "set-content", "/dev/tcp/"}

// Suspicious reports whether text holds a word a command of Scan could
// start with — cheap, to decide whether to wait for more of a stream.
func Suspicious(text string) bool {
	lower := lowered(deobfuscate.Replace(text))
	for _, p := range suspectParts {
		if strings.Contains(lower, p) {
			return true
		}
	}
	start := -1
	for i := 0; i <= len(lower); i++ {
		if i < len(lower) && isWord(lower[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 && suspectWords[lower[start:i]] {
			return true
		}
		start = -1
		if i < len(lower) && lower[i] == '|' && pipesToShell(lower[i+1:]) {
			return true
		}
	}
	return false
}

// pipesToShell: after a pipe, spaces and then sh, bash or zsh as a word.
func pipesToShell(s string) bool {
	s = strings.TrimLeft(s, " \t\r\n\f\v")
	for _, sh := range []string{"sh", "bash", "zsh"} {
		if strings.HasPrefix(s, sh) && (len(s) == len(sh) || !isWord(s[len(sh)])) {
			return true
		}
	}
	return false
}

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// lowered is text in lower case as (?i) matches it: ſ (U+017F) folds to
// s there, which strings.ToLower leaves alone (K, U+212A, it lowers).
func lowered(text string) string { return strings.ToLower(strings.ReplaceAll(text, "ſ", "s")) }

// hasAll reports whether lower holds a word of every group.
func hasAll(lower string, need [][]string) bool {
	for _, group := range need {
		found := false
		for _, w := range group {
			if strings.Contains(lower, w) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
