package teacher

import (
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

// RunCommands are the only programs a lesson may ask to run.
var RunCommands = []string{"go", "python", "node", "npm", "cargo", "dotnet", "docker"}

var plainArg = regexp.MustCompile(`^[A-Za-z0-9_./:=@,+-]+$`)

// ParseRun splits a lesson's run command into a program and its arguments. It
// is never given to a shell, and anything unusual is refused.
func ParseRun(s string) ([]string, error) {
	f := strings.Fields(s)
	if len(f) == 0 {
		return nil, fmt.Errorf("the command is empty")
	}
	if !slices.Contains(RunCommands, f[0]) {
		return nil, fmt.Errorf("the command must start with one of: %s", strings.Join(RunCommands, ", "))
	}
	for _, a := range f[1:] {
		if !plainArg.MatchString(a) {
			return nil, fmt.Errorf("%q is not allowed in the command", a)
		}
	}
	return f, nil
}

// LimitQuestions keeps the first question in s and drops any others.
func LimitQuestions(s string) string {
	var b strings.Builder
	f := &questionFilter{w: &b}
	_, _ = io.WriteString(f, s) // a strings.Builder never fails
	_ = f.Close()
	return strings.TrimSpace(b.String())
}

// questionFilter passes text through one sentence at a time and drops every
// question after the first. This is what makes "one question at most" true
// whatever Claude writes. Indented lines are code and are left alone.
type questionFilter struct {
	w     io.Writer
	buf   strings.Builder // the sentence being collected
	kept  strings.Builder // everything passed on
	asked bool
	mid   bool // buf starts in the middle of a line
	code  bool // the current line is code
	end   byte // the sentence has ended with this mark; waiting to see what follows
}

func (f *questionFilter) Write(p []byte) (int, error) {
	for _, c := range p {
		if f.end != 0 && (c == ' ' || c == '\n') {
			if err := f.flush(); err != nil {
				return 0, err
			}
		}
		f.end = 0
		if !f.mid && f.buf.Len() == 0 {
			f.code = false
		}
		f.buf.WriteByte(c)
		if !f.mid && f.buf.String() == "    " {
			f.code = true
		}
		switch {
		case c == '\n':
			if err := f.flush(); err != nil {
				return 0, err
			}
			f.mid, f.code = false, false
		case !f.code && (c == '.' || c == '!' || c == '?'):
			f.end = c
		}
	}
	return len(p), nil
}

func (f *questionFilter) flush() error {
	s := f.buf.String()
	f.buf.Reset()
	f.end = 0
	if s == "" {
		return nil
	}
	f.mid = true
	if !f.code && strings.HasSuffix(strings.TrimSpace(s), "?") {
		if f.asked {
			if !strings.HasSuffix(s, "\n") {
				return nil
			}
			s = "\n"
		}
		f.asked = true
	}
	f.kept.WriteString(s)
	_, err := io.WriteString(f.w, s)
	return err
}

// Close passes on whatever is left.
func (f *questionFilter) Close() error { return f.flush() }
