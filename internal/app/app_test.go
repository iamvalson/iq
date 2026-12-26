package app

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/iamvalson/iq/internal/claude"
	"github.com/iamvalson/iq/internal/store"
	"github.com/iamvalson/iq/internal/teacher"
	"github.com/iamvalson/iq/internal/ui"
)

// fakeClaude answers by looking at which shape was asked for.
type fakeClaude struct {
	pass    bool
	err     error
	prompts []string
}

func (f *fakeClaude) JSON(_ context.Context, r claude.Request, out any) error {
	f.prompts = append(f.prompts, r.Prompt)
	if f.err != nil {
		return f.err
	}
	var ans string
	switch {
	case strings.Contains(r.Schema, "start_stage"):
		st := `{"name":"Networks","learn":"TCP","build":"checker","reason":"No proof found."}`
		ans = `{"summary":"You start here.","start_stage":1,"stages":[` + st + `,` + st + `,` + st + `]}`
	case strings.Contains(r.Schema, "stage_finished"):
		ans = `{"strong":["requests"],"shaky":["timeouts"],"likes":[],"stage_finished":false}`
	case strings.Contains(r.Schema, "feedback"):
		p := "false"
		if f.pass {
			p = "true"
		}
		one := `"passed":` + p + `,"note":"seen","where":"main.go, line 1"}`
		ans = `{"results":[{"number":1,` + one + `,{"number":2,` + one + `,{"number":3,` + one + `],"feedback":"Look at the timeout."}`
	default:
		ans = `{"title":"What up means","greeting":"Today you build a checker.","concept":"On is not the same as useful.","links":[],
"learn_minutes":25,"build_minutes":50,"build":"A site checker.","steps":["Ask one site"],"folder":"uptime","run":"go run .","done_when":["a","b","c"]}`
	}
	return json.Unmarshal([]byte(ans), out)
}

func (f *fakeClaude) Stream(_ context.Context, r claude.Request, w io.Writer) (string, error) {
	f.prompts = append(f.prompts, r.Prompt)
	if f.err != nil {
		return "", f.err
	}
	_, err := io.WriteString(w, "Because people leave.")
	return "Because people leave.", err
}

type noWeb struct{}

func (noWeb) WorkingLinks(context.Context, []store.Link, string) []store.Link {
	return []store.Link{{Kind: "watch", Title: "Video", URL: "https://example.com/v"}}
}
func (noWeb) GitHub(context.Context, string) (string, error) { return "- mine | Go", nil }

type world struct {
	t        *testing.T
	claude   *fakeClaude
	store    *store.Store
	projects string
	now      time.Time
	opened   []string
	ran      [][]string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "iq"))
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, claude: &fakeClaude{}, store: st, projects: filepath.Join(t.TempDir(), "projects"),
		now: time.Date(2026, 12, 28, 8, 0, 0, 0, time.Local)}
}

// play types the given lines into a fresh run of IQ and returns the screen.
func (w *world) play(lines ...string) string {
	w.t.Helper()
	var out strings.Builder
	a := &App{
		UI: ui.Plain(&out), Store: w.store, GitHub: noWeb{}, Now: func() time.Time { return w.now },
		Teacher: &teacher.Teacher{Claude: w.claude, Links: noWeb{}},
		Open:    func(s string) error { w.opened = append(w.opened, s); return nil },
		Exec: func(_ context.Context, _ string, args []string) string {
			w.ran = append(w.ran, args)
			return "UP"
		},
	}
	a.Input(strings.NewReader(strings.Join(lines, "\n") + "\n"))
	if err := a.Run(w.t.Context()); err != nil {
		w.t.Fatalf("%v\n%s", err, out.String())
	}
	return out.String()
}

func (w *world) setup() []string { return []string{"", "", "", "octocat", "75", w.projects} }

func (w *world) lessons() []store.Lesson {
	w.t.Helper()
	ls, err := w.store.Lessons()
	if err != nil {
		w.t.Fatal(err)
	}
	return ls
}

func has(t *testing.T, screen string, wants ...string) {
	t.Helper()
	for _, s := range wants {
		if !strings.Contains(screen, s) {
			t.Errorf("missing %q in:\n%s", s, screen)
		}
	}
}

func TestAWholeDay(t *testing.T) {
	w := newWorld(t)

	// First morning: setup, learn, ask why, open the video, start to build.
	screen := w.play(append(w.setup(), "", "why does it matter?", "1", "", "check", "quit")...)
	has(t, screen, "Good morning", "Monday, day 1", "Done when", "On is not the same as useful.",
		"Because people leave.", "Back to: learn", "Build it", "I do not see any code yet")
	if len(w.opened) != 1 || w.opened[0] != "https://example.com/v" {
		t.Errorf("opened %v", w.opened)
	}
	if len(w.ran) != 0 {
		t.Error("nothing should run while there is no code")
	}

	// Later: IQ carries on in the same place. The work is not right yet.
	folder := filepath.Join(w.projects, "uptime")
	if err := os.WriteFile(filepath.Join(folder, "main.go"), []byte("package main"), 0o600); err != nil {
		t.Fatal(err)
	}
	screen = w.play("check", "skip", "check", "", "hint", "hint", "quit")
	has(t, screen, "Welcome back", "0 of 3", "(main.go, line 1)", "Back to: build. Still to do: a")
	if len(w.ran) != 1 {
		t.Errorf("skip should not run the command, ran %v", w.ran)
	}
	if l := w.lessons()[0]; l.Attempts != 2 || l.Hints != 2 || len(l.Talk) != 3 {
		t.Errorf("attempts %d, hints %d, talk %d", l.Attempts, l.Hints, len(l.Talk))
	}

	// Fixed: the day ends, notes are written and day 2 is prepared.
	w.claude.pass = true
	screen = w.play("check", "")
	has(t, screen, "3 of 3", "Day 1 done", "Ready: What up means")
	ls := w.lessons()
	if len(ls) != 2 || !ls[0].NotesSaved || ls[1].Step != store.StepReady || ls[1].Folder != "uptime" {
		t.Fatalf("unexpected lessons: %+v", ls)
	}

	// Same evening: no pressure. Next morning works without Claude.
	has(t, w.play(""), "Day 1 is done", "ready for tomorrow")
	w.now = w.now.AddDate(0, 0, 1)
	w.claude.err = claude.ErrOffline
	screen = w.play("", "why?", "", "quit")
	has(t, screen, "Tuesday, day 2", "On is not the same as useful.", "I cannot reach Claude", "Build it")
}

func TestComingBackAfterABreak(t *testing.T) {
	w := newWorld(t)
	w.play(append(w.setup(), "quit")...)
	l := w.lessons()[0]
	l.Step, l.NotesSaved, l.DoneAt = store.StepDone, true, w.now
	if err := w.store.SaveLesson(l); err != nil {
		t.Fatal(err)
	}
	w.now = w.now.AddDate(0, 0, 9)
	has(t, w.play("", "", "quit"), "day 2", "Quick warm-up", "step 1 of 3")
}

func TestClosingEarlyLosesNothing(t *testing.T) {
	w := newWorld(t)
	w.play(append(w.setup(), "", "", "quit")...)
	if err := os.WriteFile(filepath.Join(w.projects, "uptime", "main.go"), []byte("package main"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The limit is reached right after the last check passes.
	l := w.lessons()[0]
	l.Step, l.DoneAt = store.StepDone, w.now
	if err := w.store.SaveLesson(l); err != nil {
		t.Fatal(err)
	}
	has(t, w.play("quit"), "Writing down what you learned", "Preparing your next lesson")
	if ls := w.lessons(); len(ls) != 2 || !ls[0].NotesSaved {
		t.Errorf("unexpected lessons: %+v", ls)
	}
}

func TestOtherProjectsAreNeverRead(t *testing.T) {
	w := newWorld(t)
	mine := filepath.Join(w.projects, "uptime")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mine, "main.go"), []byte("private work"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.play(append(w.setup(), "", "", "why?", "quit")...)
	if got := w.lessons()[0].Folder; got != "uptime-2" {
		t.Errorf("folder is %q", got)
	}
	for _, p := range w.claude.prompts {
		if strings.Contains(p, "private work") {
			t.Error("another project was sent to Claude")
		}
	}
}

func TestSetupAsksAgainWhenAnAnswerIsWrong(t *testing.T) {
	w := newWorld(t)
	resume := filepath.Join(t.TempDir(), "my resume.txt")
	if err := os.WriteFile(resume, []byte("I know Go"), 0o600); err != nil {
		t.Fatal(err)
	}
	screen := w.play("", "nope.docx", "& '"+resume+"'", "", "", "5", "90", "relative", w.projects, "quit")
	has(t, screen, "I can read PDF", "from 20 to 480", "type the full folder", "Your path")
	if b, err := os.ReadFile(filepath.Join(w.store.SourcesDir(), "resume.txt")); err != nil || string(b) != "I know Go" {
		t.Errorf("resume was not kept: %q, %v", b, err)
	}
}

func TestStoppingSetupChangesNothing(t *testing.T) {
	w := newWorld(t)
	w.play("a goal")
	if _, _, err := w.store.Setup(); err == nil {
		t.Error("an unfinished setup was saved")
	}
}
