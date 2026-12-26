package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "iq"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSetup(t *testing.T) {
	s := open(t)
	if _, _, err := s.Setup(); !errors.Is(err, ErrNotSetUp) {
		t.Fatalf("got %v", err)
	}
	if err := s.SaveProfile(Profile{Goal: "SRE", Minutes: 75}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Setup(); !errors.Is(err, ErrNotSetUp) {
		t.Fatalf("a profile without a path is not finished: %v", err)
	}
	if err := s.SavePath(Path{Summary: "go"}); err != nil {
		t.Fatal(err)
	}
	if p, pa, err := s.Setup(); err != nil || p.Goal != "SRE" || pa.Summary != "go" {
		t.Errorf("got %+v %+v %v", p, pa, err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "path.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Setup(); err == nil || errors.Is(err, ErrNotSetUp) || !strings.Contains(err.Error(), "path.json") {
		t.Errorf("a damaged file should be named, got %v", err)
	}
}

func TestNotesKeepTheLearnersOwnWords(t *testing.T) {
	s := open(t)
	if err := s.SaveNotes(Notes{Strong: []string{"loops\nand more"}}); err != nil {
		t.Fatal(err)
	}
	text, err := s.NotesText()
	if err != nil {
		t.Fatal(err)
	}
	mine := "\r\n\r\nI prefer mornings.\r\n## A heading of mine\r\n"
	before, _, _ := strings.Cut(text, ownHeading)
	if err := os.WriteFile(s.NotesFile(), []byte(before+ownHeading+mine), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNotes(Notes{Shaky: []string{"timeouts"}}); err != nil {
		t.Fatal(err)
	}
	text, err = s.NotesText()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- timeouts", "I prefer mornings.", "## A heading of mine"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "loops") {
		t.Error("old notes should be replaced")
	}
}

func TestLessonsAreInOrder(t *testing.T) {
	s := open(t)
	for _, d := range []int{10, 2, 1000} {
		if err := s.SaveLesson(Lesson{Day: d}); err != nil {
			t.Fatal(err)
		}
	}
	ls, err := s.Lessons()
	if err != nil || len(ls) != 3 || ls[0].Day != 2 || ls[2].Day != 1000 {
		t.Errorf("got %+v, %v", ls, err)
	}
}

func TestAdvance(t *testing.T) {
	p := Path{Stages: []Stage{{State: Known}, {State: Current}, {State: Later}}}
	p.Advance()
	if p.Stages[1].State != Done || p.Stages[2].State != Current {
		t.Errorf("got %+v", p.Stages)
	}
	p.Advance()
	if p.Current() != nil {
		t.Error("the path should be finished")
	}
	p.Advance()
}

func TestPassed(t *testing.T) {
	if (&Lesson{}).Passed() {
		t.Error("a lesson without checks has not passed")
	}
}
