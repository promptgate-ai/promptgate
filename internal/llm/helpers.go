// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package llm

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// NewID returns prefix followed by 24 random hex characters, for
// formats that need an id the provider didn't send.
func NewID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// JoinText concatenates the text parts of parts.
func JoinText(parts []Part) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Type == PartText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// Images returns the image parts of parts.
func Images(parts []Part) []Part {
	var out []Part
	for _, p := range parts {
		if p.Type == PartImage {
			out = append(out, p)
		}
	}
	return out
}

var emptyObject = json.RawMessage("{}")

// ObjectArgs returns raw when it is a JSON object, else {}. Providers
// require objects; models occasionally emit an empty string.
func ObjectArgs(raw []byte) json.RawMessage {
	t := bytes.TrimSpace(raw)
	if len(t) > 0 && t[0] == '{' && json.Valid(t) {
		return json.RawMessage(t)
	}
	return emptyObject
}

// ToolNames maps tool call ids to tool names across the conversation;
// formats that answer calls by name (Gemini) need it.
func ToolNames(msgs []Message) map[string]string {
	names := map[string]string{}
	for _, m := range msgs {
		for _, p := range m.Parts {
			if p.Type == PartToolCall {
				names[p.ID] = p.Name
			}
		}
	}
	return names
}

// DataURL renders an inline image as a data: URL.
func DataURL(p Part) string {
	if p.URL != "" {
		return p.URL
	}
	return "data:" + p.MediaType + ";base64," + p.Data
}

// ParseDataURL splits a data: URL into media type and base64 data.
func ParseDataURL(u string) (mediaType, data string, ok bool) {
	rest, ok := strings.CutPrefix(u, "data:")
	if !ok {
		return "", "", false
	}
	meta, data, ok := strings.Cut(rest, ",")
	if !ok {
		return "", "", false
	}
	mediaType, isBase64 := strings.CutSuffix(meta, ";base64")
	if !isBase64 {
		return "", "", false
	}
	return mediaType, data, true
}

// ImagePart builds an image part from a URL, splitting data: URLs.
func ImagePart(url string) Part {
	if mt, data, ok := ParseDataURL(url); ok {
		return Part{Type: PartImage, MediaType: mt, Data: data}
	}
	return Part{Type: PartImage, URL: url}
}
