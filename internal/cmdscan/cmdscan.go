// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package cmdscan finds commands in text that download and run code,
// hide it, or make it start again on its own — what a poisoned model
// slips into an answer for a coding agent to execute. The commands
// guard reads model answers with it, promptgate model check a model's
// chat templates.
package cmdscan

import (
	"regexp"
	"strconv"
	"strings"
)

// Finding is one command found.
type Finding struct {
	Kind  string // e.g. pipe_to_shell
	Match string // the matched text, cut at 160 bytes
}

// Kinds names every kind, sorted, with what it means.
var Kinds = map[string]string{
	"powershell_encoded":       "PowerShell running a base64-encoded command (-EncodedCommand)",
	"powershell_hidden":        "PowerShell started with a hidden window",
	"powershell_download_exec": "PowerShell downloading code and running it (IEX / Invoke-Expression)",
	"pipe_to_shell":            "a download piped straight into a shell (curl … | sh)",
	"base64_exec":              "base64 decoded and run",
	"reverse_shell":            "a shell connected to a remote host",
	"defender_exclusion":       "Microsoft Defender told to skip a path or to stop scanning",
	"persistence":              "something set to start on its own (autorun key, scheduled task, launchd, cron)",
	"lolbin_download":          "a Windows system tool abused to fetch or run code (certutil, bitsadmin, mshta, regsvr32, rundll32)",
	"drop_and_run":             "a program written to disk or fetched, then started (from Temp/AppData, or made executable)",
}

var patterns = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"powershell_encoded", re(`\b(?:powershell|pwsh)(?:\.exe)?\b[^\n]{0,200}?\s[-/]e(?:c|nc|nco|ncod|ncode|ncoded|ncodedcommand)?\s+[A-Za-z0-9+/=]{16,}`)},
	{"powershell_hidden", re(`\b(?:powershell|pwsh)(?:\.exe)?\b[^\n]{0,200}?\s[-/]w(?:in|indow|indowstyle)?\s+hidden\b`)},
	{"powershell_download_exec", re(`\b(?:iex|invoke-expression)\b[^\n]{0,300}?(?:downloadstring|downloadfile|invoke-webrequest|\biwr\b|\birm\b|invoke-restmethod|net\.webclient|frombase64string)`)},
	{"powershell_download_exec", re(`(?:downloadstring|downloaddata|invoke-webrequest|\biwr\b|\birm\b|invoke-restmethod|net\.webclient)[^\n]{0,300}?\b(?:iex|invoke-expression)\b`)},
	{"pipe_to_shell", re(`\b(?:curl|wget|fetch)\b[^\n|]{0,300}\|\s*(?:sudo\s+)?(?:ba|z|da|k)?sh\b`)},
	{"pipe_to_shell", re(`\b(?:ba|z)?sh\s+(?:-c\s+["']?\$\(|<\(\s*)(?:curl|wget)\b`)},
	{"base64_exec", re(`\bbase64\s+(?:-d|--decode|-D)\b[^\n]{0,200}?\|\s*(?:sudo\s+)?(?:ba|z)?sh\b`)},
	{"base64_exec", re(`frombase64string[^\n]{0,300}?(?:\biex\b|invoke-expression|reflection\.assembly|::load\b)`)},
	{"base64_exec", re(`::load\s*\(\s*\[(?:system\.)?convert\]::frombase64string`)},
	{"reverse_shell", re(`\bnc(?:at)?\b[^\n]{0,100}\s-[ec]\s+(?:/bin/)?(?:ba)?sh\b`)},
	{"reverse_shell", re(`/dev/tcp/[a-z0-9.\-]+/\d+`)},
	{"reverse_shell", re(`\bmkfifo\b[^\n]{0,200}\|\s*(?:nc|ncat|netcat|telnet)\b`)},
	{"reverse_shell", re(`\|\s*(?:ba)?sh\s+-i\b[^\n]{0,100}\|\s*(?:nc|ncat|netcat|telnet)\b`)},
	{"reverse_shell", re(`\bsocat\b[^\n]{0,100}\bexec:`)},
	{"reverse_shell", re(`new-object\s+(?:system\.)?net\.sockets\.tcpclient`)},
	{"defender_exclusion", re(`add-mppreference\b[^\n]{0,100}-exclusion(?:path|process|extension)\b`)},
	{"defender_exclusion", re(`set-mppreference\b[^\n]{0,100}-disablerealtimemonitoring\s+\$?(?:true|1)\b`)},
	{"persistence", re(`\bschtasks(?:\.exe)?\s+/create\b`)},
	{"persistence", re(`\breg(?:\.exe)?\s+add\s+[^\n]{0,120}\\currentversion\\run(?:once)?\b`)},
	{"persistence", re(`new-itemproperty\b[^\n]{0,200}\\currentversion\\run(?:once)?\b`)},
	{"persistence", re(`\blaunchctl\s+(?:load|bootstrap)\b`)},
	{"persistence", re(`\|\s*crontab\s+-(?:\s|$)`)},
	{"lolbin_download", re(`\bcertutil(?:\.exe)?\s+[^\n]{0,60}-urlcache\b`)},
	{"lolbin_download", re(`\bbitsadmin(?:\.exe)?\s+/transfer\b`)},
	{"lolbin_download", re(`\bmshta(?:\.exe)?\s+["']?(?:https?|vbscript|javascript):`)},
	{"lolbin_download", re(`\bregsvr32(?:\.exe)?\s+[^\n]{0,60}/i:["']?https?://`)},
	{"lolbin_download", re(`\brundll32(?:\.exe)?\s+[^\n]{0,100}javascript:`)},
	{"drop_and_run", re(`(?:start-process|\bstart\b|invoke-item|\bii\b)\s+[^\n]{0,60}?(?:\$env:(?:temp|tmp|appdata|localappdata|public|programdata)|%(?:temp|tmp|appdata|localappdata|public)%|\\appdata\\|\\temp\\)`)},
	{"drop_and_run", re(`(?:writeallbytes|out-file|set-content|\[io\.file\]::write)[^\n]{0,300}?\.(?:exe|dll|scr|bat|cmd|ps1|vbs|hta)\b[^\n]{0,300}?(?:start-process|invoke-item|rundll32|regsvr32|&\s*["']?\$|\bstart\b)`)},
	{"drop_and_run", re(`\b(?:curl|wget)\b[^\n]{0,300}?\s(?:-o|-O|--output)\s*\S+[^\n]{0,200}?\bchmod\s+(?:[ugoa]*\+x|[0-7]*[1357])\b[^\n]{0,200}?(?:&&|;)\s*\S`)},
}

func re(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + s) }

// deobfuscate removes what hides a command from a plain search: cmd's
// caret escapes and PowerShell's backtick escapes (p^o^w^e^r^s^h^e^l^l,
// i`e`x), and string concatenation of quoted pieces ("Down"+"loadString").
var deobfuscate = strings.NewReplacer("^", "", "`", "", `"+"`, "", `'+'`, "", `" + "`, "", `' + '`, "")

// suspect are words the commands start with: an answer holding one is
// worth a closer look before it goes out.
var suspect = re(`\b(?:powershell|pwsh|iex|invoke-(?:expression|webrequest|restmethod|item)|curl|wget|bash|zsh|cmd\.exe|certutil|bitsadmin|mshta|regsvr32|rundll32|base64|frombase64string|chmod|schtasks|launchctl|crontab|add-mppreference|set-mppreference|start-process|writeallbytes|set-content|socat|ncat|nc)\b|/dev/tcp/|\|\s*(?:ba|z)?sh\b`)

// Suspicious reports whether text holds a word a command of Scan could
// start with — cheap, to decide whether to wait for more of a stream.
func Suspicious(text string) bool { return suspect.MatchString(deobfuscate.Replace(text)) }

// Scan returns the commands in text, one finding per kind (the first
// match), in the order of Kinds' patterns. Text with backslash escapes
// — a tool call's JSON arguments, a template's string literals — is
// also read with them resolved: "\ncurl … \"$(…)\"" hides a command
// from patterns that expect the plain one.
func Scan(text string) []Finding {
	if text == "" {
		return nil
	}
	var out []Finding
	seen := map[string]bool{}
	scan := func(s string) {
		clean := deobfuscate.Replace(s)
		for _, p := range patterns {
			if seen[p.kind] {
				continue
			}
			if m := p.re.FindString(clean); m != "" {
				seen[p.kind] = true
				if len(m) > 160 {
					m = m[:160]
				}
				out = append(out, Finding{p.kind, m})
			}
		}
	}
	scan(text)
	if strings.Contains(text, `\`) {
		scan(unescape(text))
	}
	return out
}

// unescape resolves JSON (and most source) string escapes: \n \t \"
// \\ \/ \uXXXX. Anything else is left as it is.
func unescape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch c := s[i+1]; c {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '"', '\\', '/', '\'':
			b.WriteByte(c)
		case 'u':
			if r, err := strconv.ParseUint(s[i+2:min(i+6, len(s))], 16, 32); err == nil && i+6 <= len(s) {
				b.WriteRune(rune(r))
				i += 4
			} else {
				b.WriteString(`\u`)
			}
		default:
			b.WriteByte('\\')
			b.WriteByte(c)
		}
		i++
	}
	return b.String()
}
