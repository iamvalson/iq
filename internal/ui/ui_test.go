package ui

import (
	"strings"
	"testing"
)

func TestStreamWrapsWordsAndKeepsCode(t *testing.T) {
	var b strings.Builder
	u := Plain(&b)
	u.width = 20
	long := "    func main() { keep(this, line, whole) }"
	s := u.Stream()
	for _, r := range "one two three four five\n" + long + "\nend" {
		if _, err := s.Write([]byte(string(r))); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	want := "  one two three four\n  five\n      func main() { keep(this, line, whole) }\n  end\n"
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

func TestPlainHasNoColourCodes(t *testing.T) {
	var b strings.Builder
	u := Plain(&b)
	u.Heading("Hi", "side")
	u.Result(false, "item", "note")
	stop := u.Wait("Busy")
	stop()
	stop()
	if strings.Contains(b.String(), "\x1b") {
		t.Errorf("found a colour code in %q", b.String())
	}
}
