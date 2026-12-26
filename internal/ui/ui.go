// Package ui draws IQ in a terminal.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

const maxWidth = 84

// UI writes to a terminal, or to plain text when the output is not one.
type UI struct {
	out   io.Writer
	width int
	color bool
}

// New sets up the terminal behind f.
func New(f *os.File) *UI {
	u := &UI{out: f, width: maxWidth}
	if term.IsTerminal(int(f.Fd())) {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 20 {
			u.width = min(w-2, maxWidth)
		}
		u.color = os.Getenv("NO_COLOR") == "" && enableColor(f)
	}
	return u
}

// Plain writes without colour. Used in tests.
func Plain(w io.Writer) *UI { return &UI{out: w, width: maxWidth} }

func (u *UI) paint(code, s string) string {
	if !u.color || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (u *UI) green(s string) string { return u.paint("1;32", s) }
func (u *UI) red(s string) string   { return u.paint("1;31", s) }
func (u *UI) bold(s string) string  { return u.paint("1", s) }
func (u *UI) dim(s string) string   { return u.paint("90", s) }

func (u *UI) print(s string) { _, _ = io.WriteString(u.out, s) }

// Heading starts a new part of the screen.
func (u *UI) Heading(title, side string) {
	u.print("\n" + u.green("(\"") + u.green("\\ ") + u.bold(title))
	if side != "" {
		u.print("  " + u.dim(side))
	}
	u.print("\n\n")
}

// Text prints wrapped paragraphs. Lines indented by four spaces are code and
// keep their shape.
func (u *UI) Text(s string) {
	w := u.Stream()
	_, _ = io.WriteString(w, strings.TrimSpace(s))
	w.Close()
}

// Note prints quieter text.
func (u *UI) Note(s string) { u.print(u.dim(u.wrap(s, "  ", "  ")) + "\n") }

// Sub prints quieter text that belongs to the item above it.
func (u *UI) Sub(s string) { u.print(u.dim(u.wrap(s, "     ", "     ")) + "\n") }

// Item prints a marked line, such as "1  Do this".
func (u *UI) Item(mark, s string) {
	pad := strings.Repeat(" ", utf8.RuneCountInString(mark)+4)
	body := u.wrap(s, "", pad)
	u.print("  " + u.green(mark) + "  " + body + "\n")
}

// Label prints a bold name followed by text.
func (u *UI) Label(name, s string) {
	u.print("  " + u.bold(name) + "  " + s + "\n")
}

// Result prints one check.
func (u *UI) Result(passed bool, item, note string) {
	mark := u.green("[pass]")
	if !passed {
		mark = u.red("[ no ]")
	}
	u.print("  " + mark + " " + u.wrap(item, "", "         ") + "\n")
	if note != "" {
		u.print("         " + u.dim(u.wrap(note, "", "         ")) + "\n")
	}
}

// Return shows the step to go back to.
func (u *UI) Return(step string) {
	u.print("\n  " + u.green("Back to:") + " " + u.wrap(step, "", "           ") + "\n")
}

// Problem prints something that went wrong and what to do about it.
func (u *UI) Problem(s string) {
	u.print("\n  " + u.red("!") + " " + u.wrap(s, "", "    ") + "\n")
}

// Line prints an empty line.
func (u *UI) Line() { u.print("\n") }

// Prompt shows what can be typed next.
func (u *UI) Prompt(help string) {
	if help != "" {
		u.print("\n")
		for line := range strings.SplitSeq(help, "\n") {
			u.print(u.dim(u.wrap(line, "  ", "  ")) + "\n")
		}
	}
	u.print(u.green("> "))
}

func (u *UI) wrap(s, first, rest string) string {
	var b strings.Builder
	b.WriteString(first)
	col := len(rest)
	for i, word := range strings.Fields(s) {
		n := utf8.RuneCountInString(word)
		if i > 0 {
			if col+1+n > u.width {
				b.WriteString("\n" + rest)
				col = len(rest)
			} else {
				b.WriteByte(' ')
				col++
			}
		}
		b.WriteString(word)
		col += n
	}
	return b.String()
}

// Stream returns a writer that wraps text as it arrives.
func (u *UI) Stream() *Stream { return &Stream{u: u} }

// Stream wraps words to the width of the terminal while text is still coming
// in.
type Stream struct {
	u     *UI
	word  strings.Builder
	line  strings.Builder // start of the line, until we know if it is code
	col   int
	code  bool
	space bool
	any   bool
}

func (s *Stream) Write(p []byte) (int, error) {
	for _, r := range string(p) {
		switch {
		case r == '\r':
		case r == '\n':
			s.endWord()
			s.u.print("\n")
			s.line.Reset()
			s.col, s.code, s.space, s.any = 0, false, false, false
		case s.code:
			s.u.print(string(r))
		case !s.any && r == ' ':
			s.line.WriteRune(r)
			if s.line.Len() == 4 {
				s.code, s.any = true, true
				s.u.print("      ")
			}
		case r == ' ':
			s.endWord()
			s.space = true
		default:
			s.any = true
			s.word.WriteRune(r)
		}
	}
	return len(p), nil
}

func (s *Stream) endWord() {
	w := s.word.String()
	if w == "" {
		return
	}
	s.word.Reset()
	n := utf8.RuneCountInString(w)
	switch {
	case s.col == 0:
		s.u.print("  ")
		s.col = 2
	case s.space && s.col+1+n > s.u.width:
		s.u.print("\n  ")
		s.col = 2
	case s.space:
		s.u.print(" ")
		s.col++
	}
	s.space = false
	s.u.print(w)
	s.col += n
}

// Close finishes the last line.
func (s *Stream) Close() {
	s.endWord()
	if s.any {
		s.u.print("\n")
	}
	s.any = false
}

// Wait shows that IQ is busy until the returned function is called. It is safe
// to call that function more than once.
func (u *UI) Wait(msg string) (stop func()) {
	if !u.color {
		u.print("  " + msg + "...\n")
		return func() {}
	}
	quit, gone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		frames := []string{".  ", ".. ", "...", " ..", "  .", "   "}
		start := time.Now()
		tick := time.NewTicker(160 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			side := ""
			if sec := int(time.Since(start).Seconds()); sec >= 5 {
				side = fmt.Sprintf(" %ds", sec)
			}
			u.print("\r  " + u.green("("+frames[i%len(frames)]+")") + " " + u.dim(msg+side) + "\x1b[K")
			select {
			case <-quit:
				u.print("\r\x1b[K")
				return
			case <-tick.C:
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { close(quit); <-gone }) }
}
