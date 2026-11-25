// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// menu is a list picked with the arrow keys: one option, or (multi) any
// number of them toggled with Space. It knows nothing of terminals, so
// tests drive it key by key.
type menu struct {
	options, notes []string
	multi          bool
	cur            int
	checked        []bool
}

// Keys a menu understands, as the terminal sends them.
const (
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyEnter = "\r"
	keySpace = " "
)

// handle applies one key; done ends the menu, abort cancels it.
func (m *menu) handle(key string) (done, abort bool) {
	switch key {
	case keyUp, "k":
		m.cur = (m.cur + len(m.options) - 1) % len(m.options)
	case keyDown, "j", "\t":
		m.cur = (m.cur + 1) % len(m.options)
	case keySpace, "x":
		if m.multi {
			m.checked[m.cur] = !m.checked[m.cur]
		}
	case keyEnter, "\n":
		return true, false
	case "\x03", "\x04", "\x1b", "q": // Ctrl-C, Ctrl-D, Esc
		return false, true
	default:
		if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= len(m.options) {
			m.cur = n - 1
			if !m.multi {
				return true, false
			}
		}
	}
	return false, false
}

// lines renders the menu, one string per option plus the key help.
func (m *menu) lines(p *prompter) []string {
	width := 0
	for _, o := range m.options {
		width = max(width, len(o))
	}
	out := make([]string, 0, len(m.options)+1)
	for i, o := range m.options {
		mark := "  "
		if i == m.cur {
			mark = p.accent("❯ ")
		}
		box := ""
		if m.multi {
			box = "[ ] "
			if m.checked[i] {
				box = "[" + p.accent("x") + "] "
			}
		}
		name := fmt.Sprintf("%-*s", width, o)
		if i == m.cur {
			name = p.bold(name)
		}
		out = append(out, "  "+mark+box+name+"   "+p.dim(m.notes[i]))
	}
	help := "↑/↓ move · Enter picks"
	if m.multi {
		help = "↑/↓ move · Space toggles · Enter confirms"
	}
	return append(out, "  "+p.dim(help))
}

// run shows the menu on a raw terminal until Enter, then leaves one line
// with the answer in its place.
func (m *menu) run(p *prompter, fd int, label string, answer func() string) error {
	state, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, state) }()
	fmt.Fprint(p.out, "\x1b[?25l") // hide the cursor
	defer fmt.Fprint(p.out, "\x1b[?25h")
	shown := 0
	draw := func() {
		if shown > 0 {
			fmt.Fprintf(p.out, "\x1b[%dA", shown)
		}
		ls := m.lines(p)
		for _, l := range ls {
			fmt.Fprint(p.out, "\x1b[2K"+l+"\r\n")
		}
		shown = len(ls)
	}
	draw()
	for {
		key, err := readKey(p.in)
		if err != nil {
			return err
		}
		done, abort := m.handle(key)
		if abort {
			fmt.Fprint(p.out, "\r\n")
			return errAborted
		}
		if done {
			fmt.Fprintf(p.out, "\x1b[%dA\x1b[J", shown) // the list gives way to the answer
			fmt.Fprintf(p.out, "  %s %s\r\n", label+":", p.bold(answer()))
			return nil
		}
		draw()
	}
}

// readKey reads one key press: a byte, or an escape sequence.
func readKey(in io.ByteReader) (string, error) {
	c, err := in.ReadByte()
	if err != nil || c != 0x1b {
		return string(c), err
	}
	c2, err := in.ReadByte()
	if err != nil || (c2 != '[' && c2 != 'O') {
		return "\x1b", err
	}
	c3, err := in.ReadByte()
	return "\x1b[" + string(c3), err
}

// pick asks for one of options: arrow keys on a terminal, a number or
// name otherwise.
func (p *prompter) pick(label string, options, notes []string, def int) (int, error) {
	if p.fd < 0 {
		return p.choose(label, options, notes, def)
	}
	m := &menu{options: options, notes: notes, cur: def}
	err := m.run(p, p.fd, label, func() string { return options[m.cur] })
	return m.cur, err
}

// pickMany asks which of options to turn on; checked holds the defaults
// and comes back changed.
func (p *prompter) pickMany(label string, options, notes []string, checked []bool) error {
	if p.fd >= 0 {
		m := &menu{options: options, notes: notes, multi: true, checked: checked}
		return m.run(p, p.fd, label, func() string { return onList(options, checked) })
	}
	for i, o := range options {
		fmt.Fprintf(p.out, "  %2d) %-18s %s\n", i+1, o, p.dim(notes[i]))
	}
	for {
		s, err := p.ask(label+" — numbers to turn on, space-separated", numbers(checked), nil)
		if err != nil {
			return err
		}
		next := make([]bool, len(options))
		ok := true
		if strings.EqualFold(s, "none") {
			s = ""
		}
		for _, f := range strings.Fields(strings.ReplaceAll(s, ",", " ")) {
			n, err := strconv.Atoi(f)
			if err != nil || n < 1 || n > len(options) {
				ok = false
				break
			}
			next[n-1] = true
		}
		if ok {
			copy(checked, next)
			return nil
		}
		fmt.Fprintf(p.out, "  enter numbers from 1 to %d\n", len(options))
	}
}

// numbers lists the checked positions, 1-based: "1 2 4".
func numbers(checked []bool) string {
	var s []string
	for i, c := range checked {
		if c {
			s = append(s, strconv.Itoa(i+1))
		}
	}
	if s == nil {
		return "none"
	}
	return strings.Join(s, " ")
}

func onList(options []string, checked []bool) string {
	var on []string
	for i, c := range checked {
		if c {
			on = append(on, options[i])
		}
	}
	if on == nil {
		return "none"
	}
	return strings.Join(on, ", ")
}
