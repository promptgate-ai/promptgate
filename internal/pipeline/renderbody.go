// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// renderBody builds the chat request an endpoint stands for, in the
// route's wire format. Fields the endpoint doesn't own (tools,
// response_format, user, …) pass through from the client. vals are the
// variable values, for route conditions.
func renderBody(body []byte, e *endpoint.Endpoint, fam Family) (out []byte, vals []string, err error) {
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	var f [2]jsonsniff.Field
	if err := jsonsniff.FindInto(body, f[:], "messages", "variables"); err != nil {
		return nil, nil, errors.New("the request body must be a JSON object")
	}
	msgs, vars := f[0], f[1]
	hasMsgs := msgs.Found && !isEmpty(msgs.Raw(body))
	if e.Messages {
		switch {
		case vars.Found:
			return nil, nil, errors.New("takes messages, not variables")
		case !hasMsgs:
			return nil, nil, errors.New("messages are required")
		}
		if body, err = wrapUserMessages(body, msgs, e.Template); err != nil {
			return nil, nil, err
		}
		if body, err = addSystem(body, e.System.Render(nil), fam); err != nil {
			return nil, nil, err
		}
	} else {
		if hasMsgs {
			return nil, nil, errors.New("takes variables, not messages")
		}
		var raw []byte
		if vars.Found {
			raw = vars.Raw(body)
		}
		if vals, err = e.Values(raw); err != nil {
			return nil, nil, err
		}
		if body, err = jsonsniff.Remove(body, "variables"); err != nil {
			return nil, nil, err
		}
		if body, err = setPrompt(body, e.System.Render(vals), e.Template.Render(vals), fam); err != nil {
			return nil, nil, err
		}
	}
	body, err = applyEndpoint(body, e, fam)
	return body, vals, err
}

// applyEndpoint sets the model and the endpoint's params; a client's own
// value survives only for params listed in client_params.
func applyEndpoint(body []byte, e *endpoint.Endpoint, fam Family) ([]byte, error) {
	model, err := json.Marshal(e.Config.Model)
	if err != nil {
		return nil, err
	}
	if body, err = jsonsniff.Set(body, "model", model); err != nil {
		return nil, err
	}
	for _, p := range e.Params {
		if p.Client {
			body, _, err = jsonsniff.SetIfAbsent(body, p.Key, p.Raw)
		} else {
			body, err = jsonsniff.Set(body, p.Key, p.Raw)
		}
		if err != nil {
			return nil, err
		}
	}
	if e.Output != nil && fam == FamilyOpenAI {
		// Ask for the schema where the format can carry it; a
		// response_format in params or from the client wins.
		rf := append(append([]byte(`{"type":"json_schema","json_schema":{"name":`+quote(e.Slug)+`,"schema":`), e.OutputJSON...), "}}"...)
		body, _, err = jsonsniff.SetIfAbsent(body, "response_format", rf)
	}
	return body, err
}

// setPrompt replaces the conversation with the rendered prompt. The
// endpoint owns it entirely: a client's system prompt is replaced too.
func setPrompt(body []byte, system, user string, fam Family) ([]byte, error) {
	turn := map[string]any{"role": "user", "content": user}
	msgs := []any{turn}
	if fam == FamilyAnthropic {
		if system != "" {
			raw, _ := json.Marshal(system)
			var err error
			if body, err = jsonsniff.Set(body, "system", raw); err != nil {
				return nil, err
			}
		}
	} else if system != "" {
		msgs = []any{map[string]any{"role": "system", "content": system}, turn}
	}
	raw, err := json.Marshal(msgs)
	if err != nil {
		return nil, err
	}
	return jsonsniff.Set(body, "messages", raw)
}

// addSystem puts the endpoint's system prompt before the client's: a
// leading system message (OpenAI), or the top-level system (Anthropic),
// joined with a client's own.
func addSystem(body []byte, system string, fam Family) ([]byte, error) {
	if system == "" {
		return body, nil
	}
	text, _ := json.Marshal(system)
	if fam != FamilyAnthropic {
		f, err := jsonsniff.Find(body, "messages")
		if err != nil {
			return nil, err
		}
		msg := append(append([]byte(`{"role":"system","content":`), text...), '}')
		return jsonsniff.PrependToArray(body, f[0], msg)
	}
	f, err := jsonsniff.Find(body, "system")
	if err != nil {
		return nil, err
	}
	if !f[0].Found || isEmpty(f[0].Raw(body)) {
		return jsonsniff.Set(body, "system", text)
	}
	if own, ok := f[0].String(body); ok {
		joined, _ := json.Marshal(system + "\n\n" + own)
		return jsonsniff.Replace(body, f[0], joined), nil
	}
	block := append(append([]byte(`{"type":"text","text":`), text...), '}')
	return jsonsniff.PrependToArray(body, f[0], block)
}

// wrapUserMessages applies the template's {{ input }} to every user
// message: string content, or each text part of a multi-part message.
// Other messages and fields are kept as they are.
func wrapUserMessages(body []byte, msgs jsonsniff.Field, tpl *endpoint.Template) ([]byte, error) {
	if tpl.Empty() {
		return body, nil
	}
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(msgs.Raw(body), &list); err != nil {
		return nil, errors.New("messages must be a list of message objects")
	}
	wrap := func(raw json.RawMessage) (json.RawMessage, bool) {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return raw, false
		}
		out, _ := json.Marshal(tpl.Render([]string{s}))
		return out, true
	}
	for _, m := range list {
		if string(m["role"]) != `"user"` {
			continue
		}
		if c, ok := wrap(m["content"]); ok {
			m["content"] = c
			continue
		}
		var parts []map[string]json.RawMessage
		if json.Unmarshal(m["content"], &parts) != nil {
			continue
		}
		for _, p := range parts {
			if string(p["type"]) == `"text"` {
				p["text"], _ = wrap(p["text"])
			}
		}
		m["content"], _ = json.Marshal(parts)
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	return jsonsniff.Replace(body, msgs, raw), nil
}

// isEmpty reports an empty array, string or null.
func isEmpty(raw []byte) bool {
	t := bytes.TrimSpace(raw)
	if len(t) == 2 && (t[0] == '[' && t[1] == ']' || t[0] == '"' && t[1] == '"') {
		return true
	}
	if string(t) == "null" {
		return true
	}
	if len(t) > 2 && t[0] == '[' {
		return len(bytes.TrimSpace(t[1:len(t)-1])) == 0
	}
	return false
}
