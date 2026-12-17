// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/guard/extract"
	"github.com/promptgate-ai/promptgate/internal/llm"
)

// AttachmentsGuard is the name of the attachment policy in config.
const AttachmentsGuard = "attachments"

// attachPolicy decides what happens to files in requests. With action
// log (the default) their text is extracted and every content guard
// reads it; with block, no attachment gets through at all.
type attachPolicy struct {
	Unreadable string `yaml:"unreadable"` // allow (default) or block
	Masked     string `yaml:"masked"`     // text (default) or block
	MaxBytes   any    `yaml:"max_bytes"`  // 20MB by default

	block      bool // action block: refuse every attachment
	unreadable bool // refuse attachments that can't be read
	keepFiles  bool // masked: block — refuse a PDF or Office file to mask
	maxBytes   int64
	limits     extract.Limits
}

const defaultMaxAttachment = 20 << 20

func init() {
	Register(Spec{Name: AttachmentsGuard, Order: 0, Actions: []Action{Log, Block},
		New: func(settings map[string]any) (any, error) { return newAttachPolicy(settings) }, Settings: attachPolicy{}})
}

func newAttachPolicy(settings map[string]any) (*attachPolicy, error) {
	p := &attachPolicy{}
	if err := Decode(settings, p); err != nil {
		return nil, err
	}
	switch p.Unreadable {
	case "", "allow":
	case "block":
		p.unreadable = true
	default:
		return nil, fmt.Errorf("unreadable %q is not allow or block", p.Unreadable)
	}
	switch p.Masked {
	case "", "text":
	case "block":
		p.keepFiles = true
	default:
		return nil, fmt.Errorf("masked %q is not text or block", p.Masked)
	}
	p.maxBytes = defaultMaxAttachment
	if p.MaxBytes != nil {
		n, err := parseBytes(p.MaxBytes)
		if err != nil {
			return nil, fmt.Errorf("max_bytes: %w", err)
		}
		p.maxBytes = n
	}
	p.limits = extract.DefaultLimits
	return p, nil
}

// defaultAttachments applies when content guards run and no
// attachments rule says otherwise: files are read, not refused.
func defaultAttachments() *attachPolicy {
	return &attachPolicy{maxBytes: defaultMaxAttachment, limits: extract.DefaultLimits}
}

// parseBytes reads 1048576, "512KB", "20MB" or "1GB" (binary units).
func parseBytes(v any) (int64, error) {
	if n, ok := v.(int); ok && n > 0 {
		return int64(n), nil
	}
	s, _ := v.(string)
	s = strings.ToUpper(strings.TrimSpace(s))
	mult := int64(1)
	for suffix, m := range map[string]int64{"KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30} {
		if rest, ok := strings.CutSuffix(s, suffix); ok {
			s, mult = strings.TrimSpace(rest), m
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%v is not a size such as 20MB", v)
	}
	return n * mult, nil
}

// attachment inspects one file. Text files can be masked like any
// content and are re-encoded; Office documents and PDFs can't be
// rewritten safely, so one a guard masks is replaced by its masked
// text — or, with masked: block, refuses the request.
func (s *Set) attachment(a Attachment, r *Request, res *Result) (Swap, bool) {
	p := s.attach
	if res.Blocked != nil || !s.attachRoles[a.Role] {
		return Swap{}, false
	}
	if p.block {
		res.flag(s.attachAs(Block), "attachment", 1, "Request blocked: attachments are not allowed.", "")
		return Swap{}, false
	}
	x := s.readAttachment(a, r)
	if x.unreadable != "" {
		s.unreadable(x.unreadable, res)
		return Swap{}, false
	}
	if s.sized {
		r.Chars += len([]rune(x.text))
	}
	where := string(x.format)
	masked, changed := s.scan(x.text, a.Role, where, res, r)
	switch {
	case res.Blocked != nil || !changed:
		return Swap{}, false
	case x.format != extract.Text:
		sw, ok := asText(a, x.format, masked)
		if !ok || p.keepFiles {
			res.flag(s.attachAs(Block), "unmaskable_"+where, 1,
				"Request blocked: a guardrail would mask content in a "+where+" attachment, which can't be rewritten.", where)
			return Swap{}, false
		}
		res.flag(s.attachAs(Log), "rewritten_"+where, 1, "", where)
		return sw, true
	case x.inline:
		return Swap{Value: masked}, true // inline text document
	}
	return Swap{Value: x.prefix + base64.StdEncoding.EncodeToString([]byte(masked))}, true
}

// attachText is an attachment's text, or why it has none.
type attachText struct {
	text, prefix string
	format       extract.Format
	inline       bool   // an inline text document, not encoded
	unreadable   string // the kind, when it can't be read
}

// readAttachment extracts a file's text once per request: preparers
// that read attachments see it before the scan does.
func (s *Set) readAttachment(a Attachment, r *Request) attachText {
	memo := r.Memo("guard.attachments", func() any { return map[Attachment]attachText{} }).(map[Attachment]attachText)
	if x, ok := memo[a]; ok {
		return x
	}
	p := s.attach
	raw, prefix, plain, kind := decodeAttachment(a, p.maxBytes)
	x := attachText{text: plain, prefix: prefix, format: extract.Text, inline: raw == nil, unreadable: kind}
	if raw != nil && kind == "" {
		text, format, err := p.limits.Text(raw)
		x.text, x.format = text, format
		if err != nil {
			x.unreadable = string(format)
			if errors.Is(err, extract.ErrTimeout) {
				x.unreadable = "timeout"
			}
		}
	}
	memo[a] = x
	return x
}

func (s *Set) unreadable(kind string, res *Result) {
	if s.attach.unreadable {
		res.flag(s.attachAs(Block), "unreadable_"+kind, 1, "Request blocked: the "+kind+" attachment can't be inspected.", "")
		return
	}
	res.flag(s.attachAs(Log), "unreadable_"+kind, 1, "", "")
}

// attachAs reports an attachment finding with the given action; the
// rule's own action only says whether attachments pass at all.
func (s *Set) attachAs(a Action) Guard {
	g := s.attachGuard
	g.Action = a
	return g
}

// decodeAttachment returns the file's bytes (with the data: URL prefix
// to put back when re-encoding), or the text of an inline text document,
// or the kind of an attachment that can't be read.
func decodeAttachment(a Attachment, max int64) (raw []byte, prefix, plain, unreadable string) {
	v := a.Value
	switch {
	case a.Key == "file_id":
		return nil, "", "", "file_id"
	case a.Key == "data" && a.Type == "text":
		return nil, "", v, ""
	case strings.HasPrefix(v, "http://"), strings.HasPrefix(v, "https://"), a.Key == "file_url":
		return nil, "", "", "remote_url"
	}
	if mt, data, ok := llm.ParseDataURL(v); ok {
		prefix, v = "data:"+mt+";base64,", data
	}
	if int64(base64.StdEncoding.DecodedLen(len(v))) > max {
		return nil, "", "", "too_large"
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, "", "", "undecodable"
	}
	return raw, prefix, "", ""
}
