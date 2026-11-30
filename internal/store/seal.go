// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"sync"

	"github.com/promptgate-ai/promptgate/internal/event"
)

// Sealer encrypts what the log keeps of request content, bound to a
// context; a *secretbox.Box is one.
type Sealer interface {
	Seal(plain []byte, context string) []byte
	Open(sealed []byte, context string) ([]byte, error)
}

// ErrSealed: the bodies were sealed with a key this reader doesn't have
// (another secret key, or none given). The row itself still reads.
var ErrSealed = errors.New("the request content is encrypted with a different secret key — it can't be shown")

// Body formats, stored in requests.sealed.
const (
	bodyPlain  = 0 // as sent: rows from before v0.10, or written without a sealer
	bodySealed = 1 // flate (fastest level), then sealed
)

// bodyContext binds a sealed body to its column and time, so a value
// copied to another column or row doesn't open.
func bodyContext(column string, ms int64) string {
	return "requests." + column + ":" + strconv.FormatInt(ms, 10)
}

var flaters = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(nil, flate.BestSpeed)
	return w
}}

func sealBody(s Sealer, plain []byte, column string, ms int64) []byte {
	if len(plain) == 0 {
		return nil
	}
	var buf bytes.Buffer
	zw := flaters.Get().(*flate.Writer)
	zw.Reset(&buf)
	_, _ = zw.Write(plain) // writes to a bytes.Buffer don't fail
	_ = zw.Close()
	flaters.Put(zw)
	return s.Seal(buf.Bytes(), bodyContext(column, ms))
}

func openBody(s Sealer, sealed []byte, column string, ms int64) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, nil
	}
	if s == nil {
		return nil, ErrSealed
	}
	z, err := s.Open(sealed, bodyContext(column, ms))
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", ErrSealed, err)
	}
	return io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(z)), event.MaxBody))
}

// sealing compresses and encrypts bodies before they reach the writer's
// queue, on as many goroutines as there are cores: the work happens
// after the answer went out, never on the request path, and the single
// writer only inserts.
type sealing struct {
	s   Sealer
	in  chan event.Event
	out func(event.Event) // the writer's queue
	wg  sync.WaitGroup
}

func newSealing(s Sealer, size int, out func(event.Event)) *sealing {
	g := &sealing{s: s, in: make(chan event.Event, size), out: out}
	for range runtime.GOMAXPROCS(0) {
		g.wg.Add(1)
		go func() {
			defer g.wg.Done()
			for e := range g.in {
				g.out(g.seal(e))
			}
		}()
	}
	return g
}

// seal returns e with sealed bodies; the Extra is copied, never changed
// in place, since other observers share it.
func (g *sealing) seal(e event.Event) event.Event {
	x := *e.Extra
	ms := e.Time.UnixMilli()
	x.RequestBody = sealBody(g.s, x.RequestBody, "request_body", ms)
	x.ResponseBody = sealBody(g.s, x.ResponseBody, "response_body", ms)
	x.BodiesSealed = true
	e.Extra = &x
	return e
}

// close seals what is queued and stops the goroutines.
func (g *sealing) close() {
	close(g.in)
	g.wg.Wait()
}

// hasBodies reports whether e carries content to seal.
func hasBodies(e event.Event) bool {
	return e.Extra != nil && !e.Extra.BodiesSealed && (len(e.Extra.RequestBody) > 0 || len(e.Extra.ResponseBody) > 0)
}
