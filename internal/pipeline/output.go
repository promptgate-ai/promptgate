// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/jsonschema"
)

// capture holds a whole response so it can be checked before the client
// sees it. Flush is a no-op: nothing leaves until the check passed.
type capture struct {
	header http.Header
	status int
	body   bytes.Buffer
	// mismatch is why the answer broke the output_schema; nil when it
	// matched or was not checked (an error response).
	mismatch error
}

func newCapture() *capture { return &capture{header: http.Header{}} }

func (c *capture) Header() http.Header { return c.header }

func (c *capture) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}

func (c *capture) Write(p []byte) (int, error) {
	c.WriteHeader(http.StatusOK)
	return c.body.Write(p)
}

func (c *capture) Flush() {}

// send passes the captured response on.
func (c *capture) send(w http.ResponseWriter) {
	maps.Copy(w.Header(), c.header)
	w.Header().Del("Content-Length")
	w.WriteHeader(c.status)
	_, _ = w.Write(c.body.Bytes())
}

// respond forwards the request; for an endpoint with an output_schema
// the answer is held back, checked, and asked for again up to
// output_retries times. Every attempt is logged on its own.
func (h *Engine) respond(x *exchange) {
	ep := x.ep
	if x.sess != nil {
		defer func() {
			if x.tee != nil {
				h.saveTurn(x, x.tee.answer(x.rt.family))
			}
		}()
	}
	if ep != nil && ep.Config.Cache != nil {
		if h.lookupCache(x) {
			return
		}
		defer h.storeCache(x)
	}
	if ep == nil || ep.Output == nil || x.ev.Stream {
		h.forward(x)
		return
	}
	client := x.w
	for try := 0; ; try++ {
		c := newCapture()
		x.w, x.capture = c, c
		h.forward(x)
		x.w, x.capture = client, nil
		if c.mismatch == nil || try >= ep.Config.OutputRetries {
			if c.mismatch == nil {
				c.send(client)
			} else {
				x.tee = nil // a refused answer doesn't join the session
				writeError(client, x.rt.family, http.StatusBadGateway, c.mismatch.Error())
			}
			return
		}
	}
}

// checkOutput validates a captured 2xx answer and turns a mismatch into
// a failed attempt in the log.
func (x *exchange) checkOutput() {
	c := x.capture
	if c == nil || c.status < 200 || c.status > 299 {
		return
	}
	if err := matchOutput(c.body.Bytes(), x.rt.family, x.ep); err != nil {
		c.mismatch = err
		x.ev.Status, x.ev.Err = http.StatusBadGateway, err
	}
}

// matchOutput finds the answer's text in a chat response and checks it.
func matchOutput(body []byte, fam Family, ep *endpoint.Endpoint) error {
	text, err := replyText(body, fam)
	if err != nil {
		return errors.New("the answer does not match the endpoint's output_schema: " + err.Error())
	}
	if err := ep.Output.Validate([]byte(stripFence(text))); err != nil {
		var se *jsonschema.Error
		if errors.As(err, &se) {
			return errors.New("the answer does not match the endpoint's output_schema: " + strings.Join(se.Problems, "; "))
		}
		return err
	}
	return nil
}

// replyText reads the assistant's text: OpenAI choices[0].message
// .content, or Anthropic's text blocks joined.
func replyText(body []byte, fam Family) (string, error) {
	if fam == FamilyAnthropic {
		var r struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		}
		if json.Unmarshal(body, &r) != nil {
			return "", errors.New("the response is not a message")
		}
		var b strings.Builder
		for _, c := range r.Content {
			if c.Type == "text" {
				b.WriteString(c.Text)
			}
		}
		return b.String(), nil
	}
	var r struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(body, &r) != nil || len(r.Choices) == 0 || r.Choices[0].Message.Content == nil {
		return "", errors.New("the response has no text answer")
	}
	return *r.Choices[0].Message.Content, nil
}

// stripFence removes a Markdown code fence models like to wrap JSON in.
func stripFence(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "```") {
		return s
	}
	t = strings.TrimPrefix(t, "```")
	if nl := strings.IndexByte(t, '\n'); nl >= 0 {
		t = t[nl+1:] // drop the language tag line ("json")
	}
	return strings.TrimSuffix(strings.TrimSpace(t), "```")
}
