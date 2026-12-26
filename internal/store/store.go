// Package store keeps everything IQ remembers as plain files in one folder on
// the learner's PC. That folder is never inside this repository.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Profile is what the learner told IQ during setup.
type Profile struct {
	Goal        string `json:"goal"`
	GitHub      string `json:"github,omitempty"`
	Minutes     int    `json:"minutes_each_day"`
	ProjectsDir string `json:"projects_dir"`
	Model       string `json:"model"`
}

// Stage states.
const (
	Known   = "known" // the learner's own work already proves it
	Done    = "done"  // finished with IQ
	Current = "current"
	Later   = "later"
)

// Stage is one part of the path.
type Stage struct {
	Name   string `json:"name"`
	Learn  string `json:"learn"`
	Build  string `json:"build"`
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// Path is the whole plan. It is written once and then followed.
type Path struct {
	Summary string  `json:"summary"`
	Stages  []Stage `json:"stages"`
}

// Current returns the stage the learner is on, or nil when all are finished.
func (p *Path) Current() *Stage {
	for i := range p.Stages {
		if p.Stages[i].State == Current {
			return &p.Stages[i]
		}
	}
	return nil
}

// Advance finishes the current stage and starts the next one.
func (p *Path) Advance() {
	cur := p.Current()
	if cur == nil {
		return
	}
	cur.State = Done
	for i := range p.Stages {
		if p.Stages[i].State == Later {
			p.Stages[i].State = Current
			return
		}
	}
}

// Lesson steps, in order.
const (
	StepReady = "ready"
	StepLearn = "learn"
	StepBuild = "build"
	StepDone  = "done"
)

// Link is something to watch or read.
type Link struct {
	Kind  string `json:"kind"` // watch or read
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Check is one "done when" line and the latest result for it.
type Check struct {
	Item   string `json:"item"`
	Passed bool   `json:"passed"`
	Note   string `json:"note,omitempty"`
	Where  string `json:"where,omitempty"`
}

// Turn is one question from the learner and IQ's answer.
type Turn struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// Lesson is one day.
type Lesson struct {
	Day          int       `json:"day"`
	Stage        string    `json:"stage"`
	Title        string    `json:"title"`
	Greeting     string    `json:"greeting"`
	Concept      string    `json:"concept"`
	Links        []Link    `json:"links"`
	LearnMinutes int       `json:"learn_minutes"`
	BuildMinutes int       `json:"build_minutes"`
	Build        string    `json:"build"`
	Steps        []string  `json:"steps"`
	Folder       string    `json:"folder"`
	Run          string    `json:"run"`
	DoneWhen     []Check   `json:"done_when"`
	Step         string    `json:"step"`
	Hints        int       `json:"hints"`
	Attempts     int       `json:"attempts"`
	Talk         []Turn    `json:"talk,omitempty"`
	StartedAt    time.Time `json:"started_at,omitzero"`
	DoneAt       time.Time `json:"done_at,omitzero"`
	NotesSaved   bool      `json:"notes_saved,omitempty"`
}

// Passed reports whether every check has passed.
func (l *Lesson) Passed() bool {
	for _, c := range l.DoneWhen {
		if !c.Passed {
			return false
		}
	}
	return len(l.DoneWhen) > 0
}

// ErrNotSetUp means setup has not been finished yet.
var ErrNotSetUp = errors.New("iq is not set up yet")

// Store is the IQ folder.
type Store struct{ Dir string }

// DefaultDir is ~/.iq, or IQ_HOME when it is set.
func DefaultDir() (string, error) {
	if d := os.Getenv("IQ_HOME"); d != "" {
		return filepath.Abs(d)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".iq"), nil
}

// Open creates the folder if needed.
func Open(dir string) (*Store, error) {
	for _, d := range []string{"", "lessons", "sources", "run"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	return &Store{Dir: dir}, nil
}

// SourcesDir holds the learner's resume and LinkedIn PDF.
func (s *Store) SourcesDir() string { return filepath.Join(s.Dir, "sources") }

// RunDir is an empty folder for Claude Code to run in.
func (s *Store) RunDir() string { return filepath.Join(s.Dir, "run") }

// NotesFile is the file the learner can open and edit.
func (s *Store) NotesFile() string { return filepath.Join(s.Dir, "notes.md") }

func (s *Store) write(name string, data []byte) error {
	dst := filepath.Join(s.Dir, name)
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func (s *Store) writeJSON(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return s.write(name, append(b, '\n'))
}

func (s *Store) readJSON(name string, v any) error {
	b, err := os.ReadFile(filepath.Join(s.Dir, name))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s is damaged: %w", filepath.Join(s.Dir, name), err)
	}
	return nil
}

// Setup loads the profile and path together, since one is useless without the
// other.
func (s *Store) Setup() (Profile, Path, error) {
	var pr Profile
	var pa Path
	for name, v := range map[string]any{"profile.json": &pr, "path.json": &pa} {
		if err := s.readJSON(name, v); errors.Is(err, fs.ErrNotExist) {
			return pr, pa, ErrNotSetUp
		} else if err != nil {
			return pr, pa, err
		}
	}
	return pr, pa, nil
}

// SaveProfile stores the profile.
func (s *Store) SaveProfile(p Profile) error { return s.writeJSON("profile.json", p) }

// SavePath stores the path.
func (s *Store) SavePath(p Path) error { return s.writeJSON("path.json", p) }

const ownHeading = "## My own notes"

// Notes is what IQ remembers about how the learner is doing.
type Notes struct {
	Strong []string `json:"strong"`
	Shaky  []string `json:"shaky"`
	Likes  []string `json:"likes"`
}

// NotesText returns the notes file, or an empty string before the first lesson.
func (s *Store) NotesText() (string, error) {
	b, err := os.ReadFile(s.NotesFile())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// SaveNotes rewrites IQ's part of the notes. Whatever the learner wrote under
// "My own notes" is kept word for word.
func (s *Store) SaveNotes(n Notes) error {
	old, err := s.NotesText()
	if err != nil {
		return err
	}
	own := "\n\nWrite anything here. IQ reads it and never changes it.\n"
	if _, after, found := strings.Cut(strings.ReplaceAll(old, "\r\n", "\n"), ownHeading); found {
		own = after
	}
	var b strings.Builder
	b.WriteString("# What IQ remembers about you\n")
	for _, sec := range []struct {
		name  string
		items []string
	}{{"Strong", n.Strong}, {"Shaky", n.Shaky}, {"Likes", n.Likes}} {
		fmt.Fprintf(&b, "\n## %s\n\n", sec.name)
		if len(sec.items) == 0 {
			b.WriteString("- Nothing yet\n")
		}
		for _, it := range sec.items {
			fmt.Fprintf(&b, "- %s\n", strings.Join(strings.Fields(it), " "))
		}
	}
	b.WriteString("\n" + ownHeading + own)
	return s.write("notes.md", []byte(b.String()))
}

var lessonName = regexp.MustCompile(`^day-\d{3,}\.json$`)

// Lessons returns every lesson, oldest first.
func (s *Store) Lessons() ([]Lesson, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "lessons"))
	if err != nil {
		return nil, err
	}
	var out []Lesson
	for _, e := range entries {
		if !lessonName.MatchString(e.Name()) {
			continue
		}
		var l Lesson
		if err := s.readJSON(filepath.Join("lessons", e.Name()), &l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out, nil
}

// SaveLesson stores one lesson.
func (s *Store) SaveLesson(l Lesson) error {
	return s.writeJSON(filepath.Join("lessons", fmt.Sprintf("day-%03d.json", l.Day)), l)
}
