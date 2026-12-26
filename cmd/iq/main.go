// Command iq is a personal teacher that runs in a terminal.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/iamvalson/iq/internal/app"
	"github.com/iamvalson/iq/internal/claude"
	"github.com/iamvalson/iq/internal/sources"
	"github.com/iamvalson/iq/internal/store"
	"github.com/iamvalson/iq/internal/teacher"
	"github.com/iamvalson/iq/internal/ui"
)

// version is filled in by the release build.
var version = ""

const usage = `IQ is a teacher that tells you what to learn and build today.

  iq           start or continue today's lesson
  iq path      show your whole path
  iq notes     show what IQ remembers about you
  iq setup     set your goal, files and daily time again
  iq doctor    check that everything IQ needs is working
  iq version   show the version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	screen := ui.New(os.Stdout)
	if err := run(ctx, screen, os.Args[1:]); err != nil {
		screen.Problem(app.Explain(err))
		stop()
		os.Exit(1)
	}
}

func run(ctx context.Context, screen *ui.UI, args []string) error {
	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
	}
	if len(args) > 1 {
		return fmt.Errorf("too many words after iq. Run iq help to see the commands")
	}
	switch cmd {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "-v", "--version":
		fmt.Println("iq", versionText())
		return nil
	case "", "path", "notes", "setup", "doctor":
	default:
		return fmt.Errorf("I do not know the command %q. Run iq help to see the commands", cmd)
	}

	dir, err := store.DefaultDir()
	if err != nil {
		return err
	}
	st, err := store.Open(dir)
	if err != nil {
		return err
	}
	profile, path, setupErr := st.Setup()
	a := &app.App{UI: screen, Store: st, Now: time.Now, Open: open, Exec: execute}
	switch cmd {
	case "path":
		if setupErr != nil {
			return setupErr
		}
		app.ShowPath(screen, path)
		return nil
	case "notes":
		return a.ShowNotes()
	}

	bin, err := claude.Find()
	if err != nil {
		return err
	}
	model := os.Getenv("IQ_MODEL")
	if model == "" {
		model = profile.Model
	}
	if model == "" {
		model = "sonnet"
	}
	client := &claude.Client{Bin: bin, Model: model, Dir: st.RunDir(), Env: claude.Environ()}
	if cmd == "doctor" {
		return doctor(ctx, screen, client, st, setupErr)
	}
	web := sources.NewWeb()
	a.GitHub = web
	a.Teacher = &teacher.Teacher{Claude: client, Links: web, OS: osName()}
	a.Input(os.Stdin)
	if cmd == "setup" {
		return a.Setup(ctx)
	}
	return a.Run(ctx)
}

func versionText() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "(development)"
}

func osName() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows with PowerShell"
	case "darwin":
		return "macOS"
	}
	return "Linux"
}

func doctor(ctx context.Context, screen *ui.UI, c *claude.Client, st *store.Store, setupErr error) error {
	screen.Heading("Checking IQ", versionText())
	screen.Result(true, "Claude Code is installed", c.Bin)
	screen.Result(true, "IQ's folder works", st.Dir)
	stop := screen.Wait("Asking Claude to say hello")
	start := time.Now()
	var got struct {
		OK bool `json:"ok"`
	}
	err := c.JSON(ctx, claude.Request{
		System: "You are a connection test.", Prompt: "Set ok to true.", Effort: "low",
		Schema: `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`,
	}, &got)
	stop()
	if err != nil {
		screen.Result(false, "Claude answers", app.Explain(err))
	} else {
		screen.Result(true, "Claude answers", fmt.Sprintf("model %s, %.1f seconds", c.Model, time.Since(start).Seconds()))
	}
	if errors.Is(setupErr, store.ErrNotSetUp) {
		screen.Result(false, "Setup is finished", "Run iq to do it now")
	} else {
		screen.Result(setupErr == nil, "Setup is finished", "")
	}
	return nil
}

// open shows a web page in the browser, or a folder in VS Code when it is
// installed.
func open(target string) error {
	web := strings.HasPrefix(target, "https://")
	if !web {
		if code, err := exec.LookPath("code"); err == nil {
			return exec.Command(code, target).Run()
		}
	}
	switch runtime.GOOS {
	case "windows":
		if web {
			return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Start()
		}
		return exec.Command("explorer", target).Start()
	case "darwin":
		return exec.Command("open", target).Start()
	}
	return exec.Command("xdg-open", target).Start()
}

const (
	runTime   = 60 * time.Second
	maxOutput = 12 << 10
)

// execute runs a lesson's command without a shell and returns what it printed,
// followed by how it ended.
func execute(ctx context.Context, dir string, args []string) string {
	ctx, cancel := context.WithTimeout(ctx, runTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	out := &limited{max: maxOutput}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return out.String() + fmt.Sprintf("\n[stopped by IQ after %s because it was still running]", runTime)
	case err != nil:
		return out.String() + "\n[ended with an error: " + err.Error() + "]"
	}
	return out.String() + "\n[ended normally]"
}

// limited keeps the first max bytes and quietly drops the rest.
type limited struct {
	b   []byte
	max int
	cut bool
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - len(l.b); room < len(p) {
		l.b = append(l.b, p[:room]...)
		l.cut = true
	} else {
		l.b = append(l.b, p...)
	}
	return len(p), nil
}

func (l *limited) String() string {
	s := strings.ToValidUTF8(string(l.b), "")
	if l.cut {
		s += "\n[output cut]"
	}
	return s
}
