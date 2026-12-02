// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

// Roles of content strings. The walker infers them from the document:
// a message's "role", top-level "system" / "instructions", and tool
// result blocks. Everything else (embeddings input, prompts) is user.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleSystem    = "system"
	RoleTool      = "tool"
)

// Roles lists the valid roles.
var Roles = []string{RoleUser, RoleAssistant, RoleSystem, RoleTool}

// roleOf maps a message role to a content role.
func roleOf(r string) string {
	switch r {
	case "assistant", "model":
		return RoleAssistant
	case "system", "developer":
		return RoleSystem
	case "tool", "function":
		return RoleTool
	}
	return RoleUser
}

// Attachment is a file in a request: inline base64 (Anthropic source,
// data: URLs, file_data), inline text (Anthropic text documents), or a
// reference PromptGate can't read (http URL, file id).
type Attachment struct {
	Key    string // data, file_data, url, image_url, file_url, file_id
	Value  string
	Type   string // "type" of the enclosing object: base64, text, url, …
	Role   string
	Parent string // the key of the enclosing object: source, file, …
}

// isAttachment decides whether a key holds a file. "data" and "url" are
// common words, so they count only where APIs put files: an Anthropic
// source (type base64, text or url), OpenAI image_url and input_audio.
func isAttachment(key, objType, parent string) bool {
	switch key {
	case "file_data", "file_url", "file_id", "image_url":
		return true
	case "url":
		return objType == "url" || parent == "image_url"
	case "data":
		return objType == "base64" || objType == "text" || parent == "input_audio"
	}
	return false
}

// lookahead reads the "role" and "type" of the object whose body starts
// at w.i, without moving: messages may list "content" before "role"
// (clients that sort keys, Go maps), and the role must be known before
// the content is read. Syntax errors are left to the main pass.
func (w *walker) lookahead() (role, typ string) {
	save, depth := w.i, w.depth
	defer func() { w.i, w.depth = save, depth }()
	for {
		w.skipSpace()
		if w.i >= len(w.doc) || w.doc[w.i] != '"' {
			return role, typ
		}
		ks := w.i
		ke, err := w.stringEnd()
		if err != nil {
			return role, typ
		}
		key := w.doc[ks+1 : ke-1]
		if w.skipSpace(); w.i >= len(w.doc) || w.doc[w.i] != ':' {
			return role, typ
		}
		w.i++
		w.skipSpace()
		isRole, isType := string(key) == "role", string(key) == "type"
		if isRole || isType {
			if v, ok := w.peekString(); ok {
				if isRole {
					role = v
				} else {
					typ = v
				}
			}
		}
		if w.value(true, "", "") != nil {
			return role, typ
		}
		if w.skipSpace(); w.i >= len(w.doc) || w.doc[w.i] != ',' {
			return role, typ
		}
		w.i++
	}
}

// firstKeyIs reports whether the object body at w.i starts with one of
// keys, without moving.
func (w *walker) firstKeyIs(keys ...string) bool {
	save := w.i
	defer func() { w.i = save }()
	w.skipSpace()
	if w.i >= len(w.doc) || w.doc[w.i] != '"' {
		return true // empty or broken: nothing to look ahead for
	}
	s := w.i
	e, err := w.stringEnd()
	if err != nil {
		return true
	}
	for _, k := range keys {
		if string(w.doc[s+1:e-1]) == k {
			return true
		}
	}
	return false
}
