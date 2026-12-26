package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/iamvalson/iq/internal/sources"
	"github.com/iamvalson/iq/internal/store"
)

const (
	defaultGoal    = "Become a software and systems engineer, then a site reliability engineer (SRE)"
	defaultMinutes = 75
	defaultModel   = "sonnet"
	maxDocument    = 20 << 20
)

func defaultProjects() string {
	if runtime.GOOS == "windows" {
		if fi, err := os.Stat(`C:\projects`); err == nil && fi.IsDir() {
			return `C:\projects`
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "projects"
	}
	return filepath.Join(home, "projects")
}

// field asks for one thing until the answer is usable. Enter keeps the default.
func (a *App) field(ctx context.Context, label, def string, use func(string) error) error {
	for {
		show := label
		if def != "" {
			show += "\nPress Enter for: " + def
		}
		s, err := a.read(ctx, show)
		if err != nil {
			return err
		}
		if s == "" {
			s = def
		}
		err = use(s)
		if err == nil {
			return nil
		}
		a.UI.Problem(err.Error())
	}
}

func (a *App) setup(ctx context.Context) error {
	p := a.profile
	if p.Goal == "" {
		p = store.Profile{Goal: defaultGoal, Minutes: defaultMinutes, ProjectsDir: defaultProjects(), Model: defaultModel}
	}
	a.UI.Heading("Show me where you are now", "once only")
	a.UI.Text("Six short boxes, then I write your path. Your files stay on this PC in " + a.Store.Dir +
		". I send what I need from them to Claude through your own Claude Code. I am an AI playing the part of a senior engineer, so my work stories are examples, not real events.")

	if err := a.field(ctx, "1. Your goal", p.Goal, func(s string) error { p.Goal = s; return nil }); err != nil {
		return err
	}
	docs := map[string]string{}
	doc := func(name string) func(string) error {
		return func(s string) error {
			path, err := document(s)
			if err == nil && path != "" {
				docs[name] = path
			}
			return err
		}
	}
	if err := a.field(ctx, "2. Your resume. Drag the PDF into this window, or press Enter to skip.", "", doc("resume")); err != nil {
		return err
	}
	if err := a.field(ctx, "3. Your LinkedIn profile saved as a PDF (on your profile: Resources or More, then Save to PDF). Press Enter to skip.", "", doc("linkedin")); err != nil {
		return err
	}
	ghLabel := "4. Your GitHub username"
	if p.GitHub == "" {
		ghLabel += ", or press Enter to skip"
	}
	github := "Not given."
	if err := a.field(ctx, ghLabel, p.GitHub, func(s string) error {
		if s == "" {
			return nil
		}
		stop := a.UI.Wait("Looking at your public repositories")
		text, err := a.GitHub.GitHub(ctx, s)
		stop()
		if err != nil {
			return fmt.Errorf("%w. Try again, or press Enter to go on", err)
		}
		github = text
		p.GitHub, err = sources.CleanGitHub(s)
		return err
	}); err != nil {
		return err
	}
	if err := a.field(ctx, "5. Minutes you have each day", strconv.Itoa(p.Minutes), func(s string) error {
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(s, "minutes")))
		if err != nil || n < 20 || n > 480 {
			return errors.New("type a number of minutes from 20 to 480")
		}
		p.Minutes = n
		return nil
	}); err != nil {
		return err
	}
	if err := a.field(ctx, "6. The folder where your projects live", p.ProjectsDir, func(s string) error {
		s = strings.Trim(s, `"'`)
		if !filepath.IsAbs(s) {
			return errors.New(`type the full folder, for example C:\projects`)
		}
		if err := os.MkdirAll(s, 0o755); err != nil {
			return err
		}
		p.ProjectsDir = filepath.Clean(s)
		return nil
	}); err != nil {
		return err
	}

	var files []string
	for name, src := range docs {
		dst := name + strings.ToLower(filepath.Ext(src))
		if err := a.replaceSource(name, src, dst); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(a.Store.SourcesDir())
	if err != nil {
		return err
	}
	for _, e := range entries {
		files = append(files, e.Name())
	}
	slices.Sort(files)

	stop := a.UI.Wait("Reading your work and writing your path")
	path, err := a.Teacher.WritePath(ctx, p, a.Store.SourcesDir(), files, github)
	stop()
	if err != nil {
		return err
	}
	if err := a.Store.SaveProfile(p); err != nil {
		return err
	}
	if err := a.Store.SavePath(path); err != nil {
		return err
	}
	a.profile, a.path = p, path
	ShowPath(a.UI, path)
	a.UI.Line()
	return nil
}

// document checks a dragged-in file. An empty answer means skip.
func document(s string) (string, error) {
	s = strings.TrimSpace(strings.TrimPrefix(s, "&")) // PowerShell adds & to dragged files
	s = strings.Trim(s, `"'`)
	if s == "" {
		return "", nil
	}
	switch strings.ToLower(filepath.Ext(s)) {
	case ".pdf", ".txt", ".md":
	default:
		return "", errors.New("I can read PDF, txt and md files. Save it as a PDF and try again")
	}
	fi, err := os.Stat(s)
	if err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("I cannot find a file at %s", s)
	}
	if fi.Size() > maxDocument {
		return "", errors.New("that file is over 20 MB, which is too large")
	}
	return s, nil
}

func (a *App) replaceSource(name, src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	b, err := io.ReadAll(io.LimitReader(in, maxDocument))
	if err != nil {
		return err
	}
	dir := a.Store.SourcesDir()
	for _, ext := range []string{".pdf", ".txt", ".md"} {
		if err := os.Remove(filepath.Join(dir, name+ext)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, dst), b, 0o600)
}
