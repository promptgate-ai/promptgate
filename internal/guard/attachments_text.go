// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"strings"

	"github.com/promptgate-ai/promptgate/internal/guard/extract"
	"github.com/promptgate-ai/promptgate/internal/llm"
)

// asText is the block that replaces a PDF or Office file a guard
// masked: its extracted text with the masks, as a text block of the
// API the file came in — an Anthropic text document source, an OpenAI
// Chat text part, a Responses input_text. A note at the top tells the
// model what happened. It reports false for a file it can't place.
func asText(a Attachment, format extract.Format, text string) (Swap, bool) {
	text = "[PromptGate: this " + strings.ToUpper(string(format)) + " file was replaced by its text because a " +
		"guardrail masked parts of it; images and layout are not included.]\n\n" + strings.TrimSpace(text)
	block := func(fields ...string) []byte {
		b := []byte{'{'}
		for i := 0; i < len(fields); i += 2 {
			if i > 0 {
				b = append(b, ',')
			}
			b = llm.AppendJSONString(b, fields[i])
			b = append(b, ':')
			b = llm.AppendJSONString(b, fields[i+1])
		}
		return append(b, '}')
	}
	switch {
	case a.Key == "data" && a.Type == "base64": // Anthropic source
		return Swap{Block: block("type", "text", "media_type", "text/plain", "data", text)}, true
	case a.Key == "file_data" && a.Parent == "file": // OpenAI Chat: {type: file, file: {…}}
		return Swap{Block: block("type", "text", "text", text), Up: 1}, true
	case a.Key == "file_data" && a.Type == "input_file": // Responses
		return Swap{Block: block("type", "input_text", "text", text)}, true
	}
	return Swap{}, false
}
