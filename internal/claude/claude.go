// Package claude runs the Claude Code command line tool without its window and
// reads the answer back.
package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Reasons a call can fail that the learner can do something about.
var (
	ErrNotInstalled = errors.New("the claude command was not found")
	ErrSignedOut    = errors.New("claude code is not signed in")
	ErrLimit        = errors.New("the claude usage limit was reached")
	ErrOffline      = errors.New("claude could not be reached")
)

// Request is one message to Claude.
type Request struct {
	System string // who Claude is for this message
	Prompt string
	Effort string // low, medium or high; empty means Claude Code's default

	// Schema makes the answer JSON in a fixed shape. Only used by JSON.
	Schema string
	// WebSearch lets Claude look things up online.
	WebSearch bool
	// ReadDir lets Claude read files in this folder, and only this folder.
	ReadDir string
}

// Client calls the claude command.
type Client struct {
	Bin   string
	Model string
	Dir   string // an empty folder to run in, so no project settings are picked up
	Env   []string
}

// Find locates the claude command, including the installer's own folder, which
// is not always on the PATH.
func Find() (string, error) {
	if p, err := exec.LookPath("claude"); err == nil {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", ErrNotInstalled
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name = "claude.exe"
	}
	p := filepath.Join(home, ".local", "bin", name)
	if _, err := os.Stat(p); err != nil {
		return "", ErrNotInstalled
	}
	return p, nil
}

// Environ is the current environment without API keys, so that IQ always uses
// the signed-in Claude plan and never creates a separate API bill.
func Environ() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN":
			continue
		}
		env = append(env, kv)
	}
	return env
}

func (c *Client) args(r Request) []string {
	a := []string{
		"-p",
		"--strict-mcp-config",   // no connected apps
		"--setting-sources", "", // no personal hooks or settings
		"--no-session-persistence",
		"--permission-mode", "dontAsk", // refuse anything not allowed below
		"--system-prompt", r.System,
	}
	if c.Model != "" {
		a = append(a, "--model", c.Model)
	}
	if r.Effort != "" {
		a = append(a, "--effort", r.Effort)
	}
	var tools []string
	if r.WebSearch {
		tools = append(tools, "WebSearch")
	}
	if r.ReadDir != "" {
		tools = append(tools, "Read")
	}
	a = append(a, "--tools", strings.Join(tools, ","))
	if r.WebSearch {
		a = append(a, "--allowedTools", "WebSearch")
	}
	return a
}

func (c *Client) command(ctx context.Context, r Request, extra ...string) (*exec.Cmd, *bytes.Buffer) {
	cmd := exec.CommandContext(ctx, c.Bin, append(c.args(r), extra...)...)
	cmd.Dir = c.Dir
	if r.ReadDir != "" {
		cmd.Dir = r.ReadDir
	}
	cmd.Env = c.Env
	cmd.Stdin = strings.NewReader(r.Prompt)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	return cmd, &stderr
}

type result struct {
	Type       string          `json:"type"`
	IsError    bool            `json:"is_error"`
	Result     string          `json:"result"`
	Structured json.RawMessage `json:"structured_output"`
}

// JSON asks for an answer in the shape of r.Schema and decodes it into out.
func (c *Client) JSON(ctx context.Context, r Request, out any) error {
	cmd, stderr := c.command(ctx, r, "--output-format", "json", "--json-schema", r.Schema)
	raw, runErr := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var res result
	if err := json.Unmarshal(raw, &res); err != nil {
		return explain(string(raw)+" "+stderr.String(), runErr)
	}
	if res.IsError || runErr != nil {
		return explain(res.Result+" "+stderr.String(), runErr)
	}
	if len(res.Structured) == 0 || string(res.Structured) == "null" {
		return errors.New("claude did not answer in the expected shape")
	}
	if err := json.Unmarshal(res.Structured, out); err != nil {
		return fmt.Errorf("reading claude's answer: %w", err)
	}
	return nil
}

// Stream writes the answer to w as it is being written and returns all of it.
func (c *Client) Stream(ctx context.Context, r Request, w io.Writer) (string, error) {
	cmd, stderr := c.command(ctx, r, "--output-format", "stream-json", "--verbose", "--include-partial-messages")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", explain("", err)
	}

	var text strings.Builder
	var final *result
	var writeErr error
	lines := bufio.NewReader(stdout)
	for {
		line, readErr := lines.ReadBytes('\n')
		if len(line) > 0 {
			delta, res := parseLine(line)
			if res != nil {
				final = res
			}
			if delta != "" && writeErr == nil {
				text.WriteString(delta)
				_, writeErr = io.WriteString(w, delta)
			}
		}
		if readErr != nil {
			break
		}
	}
	runErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return text.String(), ctx.Err()
	case writeErr != nil:
		return text.String(), writeErr
	case final == nil:
		return text.String(), explain(stderr.String(), runErr)
	case final.IsError || runErr != nil:
		return text.String(), explain(final.Result+" "+stderr.String(), runErr)
	}
	return text.String(), nil
}

func parseLine(line []byte) (string, *result) {
	var ev struct {
		Type  string `json:"type"`
		Event struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
		} `json:"event"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return "", nil
	}
	switch {
	case ev.Type == "result":
		var res result
		if json.Unmarshal(line, &res) != nil {
			return "", nil
		}
		return "", &res
	case ev.Type == "stream_event" && ev.Event.Delta.Type == "text_delta":
		return ev.Event.Delta.Text, nil
	}
	return "", nil
}

// explain turns Claude Code's own error text into one of the errors above.
func explain(msg string, err error) error {
	low := strings.ToLower(msg)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist):
		return ErrNotInstalled
	case has("hit your limit", "usage limit", "limit reached", "rate limit", "rate_limit", "session limit", "weekly limit"):
		return ErrLimit
	case has("/login", "not logged in", "authentication", "oauth token", "invalid api key"):
		return ErrSignedOut
	case has("unable to connect", "connection error", "enotfound", "econnrefused", "econnreset", "etimedout", "network", "fetch failed"):
		return ErrOffline
	}
	msg = strings.TrimSpace(msg)
	if r := []rune(msg); len(r) > 300 {
		msg = string(r[:300]) + "..."
	}
	if msg == "" && err != nil {
		msg = err.Error()
	}
	return fmt.Errorf("claude code failed: %s", msg)
}
