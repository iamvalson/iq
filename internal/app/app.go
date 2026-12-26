// Package app runs the day: greeting, learn, build, check, and getting the
// next lesson ready.
package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamvalson/iq/internal/claude"
	"github.com/iamvalson/iq/internal/sources"
	"github.com/iamvalson/iq/internal/store"
	"github.com/iamvalson/iq/internal/teacher"
	"github.com/iamvalson/iq/internal/ui"
)

// GitHub looks up a user's public work.
type GitHub interface {
	GitHub(ctx context.Context, user string) (string, error)
}

// App is one run of IQ.
type App struct {
	UI      *ui.UI
	Store   *store.Store
	Teacher *teacher.Teacher
	GitHub  GitHub
	Now     func() time.Time
	// Open opens a web page or a project folder on the PC.
	Open func(target string) error
	// Exec runs a lesson's command and returns what it printed.
	Exec func(ctx context.Context, dir string, args []string) string

	lines   chan string
	profile store.Profile
	path    store.Path
	lesson  store.Lesson
}

// errQuit ends the program normally.
var errQuit = errors.New("quit")

// Input starts reading what the learner types.
func (a *App) Input(r io.Reader) {
	a.lines = make(chan string)
	go func() {
		defer close(a.lines)
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			a.lines <- strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		}
	}()
}

func (a *App) read(ctx context.Context, help string) (string, error) {
	a.UI.Prompt(help)
	select {
	case <-ctx.Done():
		return "", errQuit
	case s, ok := <-a.lines:
		if !ok {
			return "", errQuit
		}
		return s, nil
	}
}

// Run starts the day.
func (a *App) Run(ctx context.Context) error {
	err := a.run(ctx)
	if errors.Is(err, errQuit) || errors.Is(err, context.Canceled) {
		a.UI.Line()
		a.UI.Note("Saved. See you next time.")
		return nil
	}
	return err
}

func (a *App) run(ctx context.Context) error {
	var err error
	a.profile, a.path, err = a.Store.Setup()
	if errors.Is(err, store.ErrNotSetUp) {
		if err := a.setup(ctx); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if err := a.prepare(ctx); err != nil {
		return err
	}
	return a.day(ctx)
}

// Setup runs the first-time questions on their own.
func (a *App) Setup(ctx context.Context) error {
	a.profile, a.path, _ = a.Store.Setup() // old answers become the defaults
	err := a.setup(ctx)
	if errors.Is(err, errQuit) || errors.Is(err, context.Canceled) {
		a.UI.Line()
		a.UI.Note("Setup was not finished, so nothing changed. Run iq setup to try again.")
		return nil
	}
	return err
}

func latest(ls []store.Lesson) *store.Lesson {
	if len(ls) == 0 {
		return nil
	}
	return &ls[len(ls)-1]
}

// prepare makes sure there is a lesson to work on. It finishes whatever was
// left undone last time: notes first, then the next lesson. When a lesson is
// already waiting it does nothing, so IQ opens at once and works offline.
func (a *App) prepare(ctx context.Context) error {
	past, err := a.Store.Lessons()
	if err != nil {
		return err
	}
	last := latest(past)
	if last != nil && last.Step != store.StepDone {
		a.lesson = *last
		return nil
	}
	notes, err := a.Store.NotesText()
	if err != nil {
		return err
	}
	if last != nil && !last.NotesSaved {
		stop := a.UI.Wait("Writing down what you learned")
		n, finished, err := a.Teacher.Remember(ctx, a.path, notes, past, *last)
		stop()
		if err != nil {
			return err
		}
		if finished {
			a.path.Advance()
			if err := a.Store.SavePath(a.path); err != nil {
				return err
			}
		}
		if err := a.Store.SaveNotes(n); err != nil {
			return err
		}
		last.NotesSaved = true
		if err := a.Store.SaveLesson(*last); err != nil {
			return err
		}
		if finished {
			a.UI.Text(fmt.Sprintf("You finished the stage %q.", last.Stage))
			a.UI.Line()
		}
		if notes, err = a.Store.NotesText(); err != nil {
			return err
		}
	}
	if a.path.Current() == nil {
		a.UI.Heading("You finished the whole path", "")
		a.UI.Text("Every stage is done. Run iq setup with a new goal when you want the next one.")
		return errQuit
	}
	stop := a.UI.Wait("Preparing your next lesson, about a minute")
	l, err := a.Teacher.NextLesson(ctx, a.profile, a.path, notes, past)
	stop()
	if err != nil {
		return err
	}
	if l.Folder, err = a.freeFolder(l.Folder, past); err != nil {
		return err
	}
	a.lesson = l
	return a.Store.SaveLesson(l)
}

// freeFolder keeps a lesson out of folders that belong to the learner's other
// projects, so IQ never reads those.
func (a *App) freeFolder(name string, past []store.Lesson) (string, error) {
	for _, l := range past {
		if l.Folder == name {
			return name, nil
		}
	}
	for i := 1; i < 100; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s-%d", name, i)
		}
		_, err := os.Lstat(filepath.Join(a.profile.ProjectsDir, try))
		if errors.Is(err, os.ErrNotExist) {
			return try, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("could not find a free folder name for %q", name)
}

func (a *App) folder() string { return filepath.Join(a.profile.ProjectsDir, a.lesson.Folder) }

func dayNumber(t time.Time) int {
	y, m, d := t.Local().Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func (a *App) day(ctx context.Context) error {
	past, err := a.Store.Lessons()
	if err != nil {
		return err
	}
	var before *store.Lesson
	if len(past) > 1 {
		before = &past[len(past)-2]
	}
	if a.lesson.Step == store.StepReady {
		if before != nil && dayNumber(before.DoneAt) == dayNumber(a.Now()) {
			a.UI.Heading(fmt.Sprintf("Day %d is done", before.Day), "")
			a.UI.Text(fmt.Sprintf("Good work. Day %d is ready for tomorrow: %s.", a.lesson.Day, a.lesson.Title))
			s, err := a.read(ctx, "Type start to begin it now, or press Enter to close.")
			if err != nil {
				return err
			}
			if !strings.EqualFold(s, "start") {
				return errQuit
			}
		} else {
			a.morning()
			s, err := a.read(ctx, "Press Enter to start, or type quit for not now.")
			if err != nil {
				return err
			}
			if isQuit(s) {
				return errQuit
			}
		}
		if before != nil {
			if err := a.refresh(ctx, *before); err != nil {
				return err
			}
		}
		a.lesson.StartedAt = a.Now()
		if err := a.goTo(store.StepLearn); err != nil {
			return err
		}
	} else {
		a.UI.Heading("Welcome back", fmt.Sprintf("Day %d: %s", a.lesson.Day, a.lesson.Title))
		a.UI.Text("You stopped in the middle, so we carry on from there.")
	}
	return a.work(ctx)
}

func (a *App) morning() {
	hello := "Good evening"
	switch h := a.Now().Hour(); {
	case h < 12:
		hello = "Good morning"
	case h < 17:
		hello = "Good afternoon"
	}
	l := a.lesson
	a.UI.Heading(hello, fmt.Sprintf("%s, day %d", a.Now().Weekday(), l.Day))
	a.UI.Text(l.Greeting)
	a.UI.Line()
	a.UI.Label("Learn", fmt.Sprintf("%s (%d min)", l.Title, l.LearnMinutes))
	a.UI.Label("Build", fmt.Sprintf("%d min", l.BuildMinutes))
	a.UI.Note(l.Build)
	a.UI.Line()
	a.UI.Label("Done when", "")
	for i, c := range l.DoneWhen {
		a.UI.Item(strconv.Itoa(i+1), c.Item)
	}
}

func (a *App) refresh(ctx context.Context, last store.Lesson) error {
	if last.DoneAt.IsZero() || dayNumber(a.Now())-dayNumber(last.DoneAt) < 4 {
		return nil
	}
	notes, err := a.Store.NotesText()
	if err != nil {
		return err
	}
	a.UI.Heading("Quick warm-up", "about 10 minutes")
	_, err = a.answer(ctx, func(w io.Writer) (string, error) {
		return a.Teacher.Refresher(ctx, a.lesson, notes, last, a.Now().Sub(last.DoneAt), w)
	})
	if err != nil {
		return a.soft(err) // the lesson itself is ready, so carry on
	}
	_, err = a.read(ctx, "Press Enter when you are ready for today's lesson.")
	return err
}

func (a *App) goTo(step string) error {
	a.lesson.Step = step
	return a.Store.SaveLesson(a.lesson)
}

func (a *App) show() {
	l := a.lesson
	switch l.Step {
	case store.StepLearn:
		a.UI.Heading(l.Title, fmt.Sprintf("step 1 of 3: learn, %d min", l.LearnMinutes))
		a.UI.Text(l.Concept)
		a.UI.Line()
		for i, k := range l.Links {
			word := "Read: "
			if k.Kind == "watch" {
				word = "Watch: "
			}
			a.UI.Item(strconv.Itoa(i+1), word+k.Title)
			a.UI.Sub(k.URL)
		}
	case store.StepBuild:
		a.UI.Heading("Build it", fmt.Sprintf("step 2 of 3: build, %d min", l.BuildMinutes))
		a.UI.Text(l.Build)
		a.UI.Line()
		for i, s := range l.Steps {
			a.UI.Item(strconv.Itoa(i+1), s)
		}
		a.UI.Line()
		a.UI.Label("Folder", a.folder())
		if l.Run != "" {
			a.UI.Label("Run", l.Run)
		}
		a.UI.Line()
		a.UI.Label("Done when", "")
		for _, c := range l.DoneWhen {
			a.UI.Result(c.Passed, c.Item, "")
		}
	}
}

// back is the step the learner returns to after any question.
func (a *App) back() string {
	if a.lesson.Step == store.StepLearn {
		return "learn, " + a.lesson.Title + ". Press Enter when you are ready to build."
	}
	for _, c := range a.lesson.DoneWhen {
		if a.lesson.Attempts > 0 && !c.Passed {
			return "build. Still to do: " + c.Item
		}
	}
	return "build, " + a.lesson.Title + ". Type check when it works."
}

func (a *App) help() string {
	if a.lesson.Step == store.StepLearn {
		return "Type a number to open a link, or ask me anything. Press Enter when you are ready to build."
	}
	return "Commands: check, hint, open (your editor), lesson, path, notes, quit. Anything else you type is a question for me."
}

func (a *App) work(ctx context.Context) error {
	a.show()
	help := a.help()
	for {
		s, err := a.read(ctx, help)
		if err != nil {
			return err
		}
		if isQuit(s) {
			return errQuit
		}
		help = ""
		learning := a.lesson.Step == store.StepLearn
		switch cmd := strings.ToLower(s); cmd {
		case "path":
			ShowPath(a.UI, a.path)
		case "notes":
			if err := a.ShowNotes(); err != nil {
				return err
			}
		case "help", "?":
			help = a.help()
		case "lesson":
			if !learning {
				a.showLearn()
			}
			a.show()
		case "hint", "stuck":
			err = a.hint(ctx)
		case "open":
			if !learning {
				a.openTarget(a.folder())
			} else if len(a.lesson.Links) > 0 {
				a.openTarget(a.lesson.Links[0].URL)
			}
		case "", "next", "build", "check", "done":
			if learning {
				if err := os.MkdirAll(a.folder(), 0o755); err != nil {
					return err
				}
				if err := a.goTo(store.StepBuild); err != nil {
					return err
				}
				a.show()
				help = a.help()
				continue
			}
			if cmd == "" {
				help = a.help()
				continue
			}
			var finished bool
			if finished, err = a.check(ctx); err == nil && finished {
				return a.finish(ctx)
			}
		default:
			if n, convErr := strconv.Atoi(cmd); convErr == nil {
				if n >= 1 && n <= len(a.lesson.Links) {
					a.openTarget(a.lesson.Links[n-1].URL)
				}
				break
			}
			err = a.ask(ctx, s)
		}
		if err != nil {
			if err = a.soft(err); err != nil {
				return err
			}
		}
	}
}

func isQuit(s string) bool {
	switch strings.ToLower(s) {
	case "quit", "exit", "q":
		return true
	}
	return false
}

func (a *App) showLearn() {
	step := a.lesson.Step
	a.lesson.Step = store.StepLearn
	a.show()
	a.lesson.Step = step
}

func (a *App) openTarget(t string) {
	if err := a.Open(t); err != nil {
		a.UI.Problem("I could not open it. Here it is: " + t)
	}
}

// soft shows problems the day can continue after, such as no internet, and
// returns the ones it cannot.
func (a *App) soft(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, errQuit) {
		return err
	}
	a.UI.Problem(Explain(err))
	return nil
}

// Explain says what went wrong and what to do about it, in plain words.
func Explain(err error) string {
	switch {
	case errors.Is(err, claude.ErrNotInstalled):
		return "I cannot find Claude Code. Install it, open a new terminal, and check that claude --version works."
	case errors.Is(err, claude.ErrSignedOut):
		return "Claude Code is not signed in. Run claude once, sign in, then start iq again."
	case errors.Is(err, claude.ErrLimit):
		return "You have reached your Claude limit for now. Your lesson is saved. Keep building, and ask or check again after the limit resets."
	case errors.Is(err, claude.ErrOffline):
		return "I cannot reach Claude, so check your internet. Your lesson is saved and you can keep building."
	}
	return err.Error()
}

// answer streams a reply, showing the busy sign until the first words arrive.
func (a *App) answer(ctx context.Context, say func(io.Writer) (string, error)) (string, error) {
	a.UI.Line()
	stop := a.UI.Wait("Thinking")
	defer stop()
	out := a.UI.Stream()
	text, err := say(writerFunc(func(p []byte) (int, error) {
		stop()
		return out.Write(p)
	}))
	stop()
	out.Close()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return text, err
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func (a *App) code() (string, error) {
	code, err := sources.Project(a.folder())
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return code, err
}

func (a *App) ask(ctx context.Context, q string) error {
	return a.talk(ctx, q, func(notes, code string, w io.Writer) (string, error) {
		return a.Teacher.Ask(ctx, a.lesson, notes, code, q, w)
	})
}

func (a *App) hint(ctx context.Context) error {
	if a.lesson.Step == store.StepLearn {
		return a.ask(ctx, "Can you explain this idea again in a simpler way?")
	}
	level := a.lesson.Hints + 1
	err := a.talk(ctx, "I am stuck", func(notes, code string, w io.Writer) (string, error) {
		return a.Teacher.Hint(ctx, a.lesson, notes, code, level, w)
	})
	if err != nil {
		return err
	}
	if level < 3 {
		a.UI.Note("Type hint again for a bigger one.")
	}
	a.lesson.Hints = level
	return a.Store.SaveLesson(a.lesson)
}

func (a *App) talk(ctx context.Context, q string, say func(notes, code string, w io.Writer) (string, error)) error {
	notes, err := a.Store.NotesText()
	if err != nil {
		return err
	}
	code, err := a.code()
	if err != nil {
		return err
	}
	text, err := a.answer(ctx, func(w io.Writer) (string, error) { return say(notes, code, w) })
	if err != nil {
		return err
	}
	a.UI.Return(a.back())
	a.lesson.Talk = append(a.lesson.Talk, store.Turn{Question: q, Answer: text})
	return a.Store.SaveLesson(a.lesson)
}

func (a *App) check(ctx context.Context) (bool, error) {
	code, err := a.code()
	if err != nil {
		return false, err
	}
	if code == "" {
		a.UI.Text("I do not see any code yet. Save your files in this folder, then type check again:")
		a.UI.Label("Folder", a.folder())
		return false, nil
	}
	output := "The learner chose not to run it."
	if a.lesson.Run != "" {
		args, err := teacher.ParseRun(a.lesson.Run)
		if err != nil {
			return false, err
		}
		s, err := a.read(ctx, fmt.Sprintf("I will run this in your folder: %s\nPress Enter to run it, or type skip.", a.lesson.Run))
		if err != nil {
			return false, err
		}
		if s == "" {
			stop := a.UI.Wait("Running your code")
			output = sources.Redact(a.Exec(ctx, a.folder(), args))
			stop()
		}
	}
	stop := a.UI.Wait("Reading your work")
	results, feedback, err := a.Teacher.Check(ctx, a.lesson, code, output)
	stop()
	if err != nil {
		return false, err
	}
	a.lesson.DoneWhen = results
	a.lesson.Attempts++
	passed := 0
	for _, r := range results {
		if r.Passed {
			passed++
		}
	}
	a.UI.Heading(fmt.Sprintf("%d of %d", passed, len(results)), "step 3 of 3: check")
	for _, r := range results {
		note := r.Note
		if !r.Passed && r.Where != "" {
			note += " (" + r.Where + ")"
		}
		a.UI.Result(r.Passed, r.Item, note)
	}
	a.UI.Line()
	a.UI.Text(feedback)
	if !a.lesson.Passed() {
		a.UI.Return(a.back())
	}
	return a.lesson.Passed(), a.Store.SaveLesson(a.lesson)
}

func (a *App) finish(ctx context.Context) error {
	a.lesson.DoneAt = a.Now()
	if err := a.goTo(store.StepDone); err != nil {
		return err
	}
	a.UI.Heading(fmt.Sprintf("Day %d done", a.lesson.Day), "")
	a.UI.Text("I am getting your next lesson ready now, so it opens at once next time. If you close this window, I will do it when you come back.")
	a.UI.Line()
	if err := a.prepare(ctx); err != nil {
		return a.soft(err)
	}
	a.UI.Text("Ready: " + a.lesson.Title + ". See you tomorrow.")
	return nil
}

// ShowNotes prints IQ's memory and where to correct it.
func (a *App) ShowNotes() error {
	n, err := a.Store.NotesText()
	if err != nil {
		return err
	}
	a.UI.Line()
	if n == "" {
		a.UI.Text("No notes yet. I write them after your first finished lesson.")
		return nil
	}
	a.UI.Text(n)
	a.UI.Line()
	a.UI.Note("Something wrong? Edit this file and I will use your version: " + a.Store.NotesFile())
	return nil
}

// ShowPath prints the whole plan.
func ShowPath(u *ui.UI, p store.Path) {
	u.Heading("Your path", "")
	u.Text(p.Summary)
	u.Line()
	for i, s := range p.Stages {
		state := map[string]string{
			store.Known: "you knew this", store.Done: "done", store.Current: "you are here", store.Later: "later",
		}[s.State]
		u.Item(strconv.Itoa(i+1), fmt.Sprintf("%s (%s)", s.Name, state))
		if s.State == store.Current {
			u.Sub(s.Reason)
			u.Sub("Build: " + s.Build)
		}
	}
}
