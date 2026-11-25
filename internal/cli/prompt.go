// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"

	"github.com/promptgate-ai/promptgate/internal/console"
)

// errAborted ends an interactive dialog on end of input (Ctrl-D).
var errAborted = errors.New("aborted")

// prompter asks questions on the terminal. Every question has a default
// that Enter accepts.
type prompter struct {
	in     io.ByteReader
	out    io.Writer
	secret func() (string, error)
	color  bool
	fd     int // the terminal for arrow-key menus; -1 asks line by line
}

func (a *App) prompter() *prompter {
	in := a.In
	if in == nil {
		in = os.Stdin
	}
	// Byte by byte, unbuffered: a buffer could swallow input meant for
	// the hidden key prompt, which reads the terminal directly.
	p := &prompter{in: byteReader{in}, out: a.Out, color: a.color(), fd: -1}
	if f, ok := in.(*os.File); ok && a.In == nil && console.IsTerminal(f) && a.terminal() {
		p.fd = int(f.Fd())
	}
	p.secret = a.ReadSecret
	if p.secret == nil {
		p.secret = func() (string, error) {
			if f, ok := in.(*os.File); ok && console.IsTerminal(f) {
				b, err := term.ReadPassword(int(f.Fd()))
				fmt.Fprintln(p.out)
				return strings.TrimSpace(string(b)), err
			}
			return p.line()
		}
	}
	return p
}

// interactive reports whether setup may ask questions: both input and
// output are terminals (or a test says so).
func (a *App) interactive() bool {
	if !a.terminal() {
		return false
	}
	if a.In != nil {
		return true // injected input (tests)
	}
	return console.IsTerminal(os.Stdin)
}

// byteReader reads one byte per call; terminal input is a few bytes.
type byteReader struct{ r io.Reader }

func (b byteReader) ReadByte() (byte, error) {
	var c [1]byte
	for {
		n, err := b.r.Read(c[:])
		if n == 1 {
			return c[0], nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// line reads up to a newline; end of input before any byte aborts.
func (p *prompter) line() (string, error) {
	var b strings.Builder
	for {
		c, err := p.in.ReadByte()
		if errors.Is(err, io.EOF) && b.Len() > 0 {
			break
		}
		if errors.Is(err, io.EOF) {
			return "", errAborted
		}
		if err != nil {
			return "", err
		}
		if c == '\n' {
			break
		}
		b.WriteByte(c)
	}
	return strings.TrimSpace(b.String()), nil
}

func (p *prompter) bold(s string) string {
	if p.color {
		return "\033[1m" + s + "\033[0m"
	}
	return s
}

func (p *prompter) accent(s string) string {
	if p.color {
		return "\033[36m" + s + "\033[0m"
	}
	return s
}

func (p *prompter) dim(s string) string {
	if p.color {
		return "\033[2m" + s + "\033[0m"
	}
	return s
}

// heading starts a step of a dialog.
func (p *prompter) heading(step, of int, title string) {
	fmt.Fprintf(p.out, "\n%s %s\n", p.dim(fmt.Sprintf("[%d/%d]", step, of)), p.bold(title))
}

// ask returns the answer, def on Enter; valid may reject an answer,
// which is asked again.
func (p *prompter) ask(label, def string, valid func(string) error) (string, error) {
	for {
		fmt.Fprintf(p.out, "%s %s: ", label, p.dim("["+def+"]"))
		s, err := p.line()
		if err != nil {
			return "", err
		}
		if s == "" {
			s = def
		}
		if valid == nil {
			return s, nil
		}
		if verr := valid(s); verr != nil {
			fmt.Fprintf(p.out, "  %s\n", verr)
			continue
		}
		return s, nil
	}
}

// confirm asks a yes/no question.
func (p *prompter) confirm(label string, def bool) (bool, error) {
	hint := "Y/n"
	if !def {
		hint = "y/N"
	}
	for {
		fmt.Fprintf(p.out, "%s %s: ", label, p.dim("["+hint+"]"))
		s, err := p.line()
		if err != nil {
			return false, err
		}
		switch strings.ToLower(s) {
		case "":
			return def, nil
		case "y", "yes", "j", "ja":
			return true, nil
		case "n", "no", "nein":
			return false, nil
		}
		fmt.Fprintln(p.out, "  please answer y or n")
	}
}

// choose lists options and returns the index picked by number or name.
func (p *prompter) choose(label string, options, notes []string, def int) (int, error) {
	for i, o := range options {
		fmt.Fprintf(p.out, "  %2d) %-14s %s\n", i+1, o, p.dim(notes[i]))
	}
	pick := func(s string) (int, bool) {
		if n, err := strconv.Atoi(s); err == nil && n >= 1 && n <= len(options) {
			return n - 1, true
		}
		for i, o := range options {
			if strings.EqualFold(o, s) {
				return i, true
			}
		}
		return 0, false
	}
	s, err := p.ask(label, options[def], func(s string) error {
		if _, ok := pick(s); !ok {
			return fmt.Errorf("enter a number from 1 to %d or a name", len(options))
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	i, _ := pick(s)
	return i, nil
}

// password reads a secret without echo.
func (p *prompter) password(label string) (string, error) {
	fmt.Fprintf(p.out, "%s: ", label)
	return p.secret()
}
