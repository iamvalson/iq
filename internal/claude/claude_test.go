package claude

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain lets this test program stand in for the claude command.
func TestMain(m *testing.M) {
	if mode := os.Getenv("FAKE_CLAUDE"); mode != "" {
		os.Exit(pretend(mode))
	}
	os.Exit(m.Run())
}

func pretend(mode string) int {
	in, _ := io.ReadAll(os.Stdin)
	switch mode {
	case "json":
		os.Stdout.WriteString(`{"type":"result","is_error":false,"result":"","structured_output":{"said":"` + strings.TrimSpace(string(in)) + `"}}`)
	case "noshape":
		os.Stdout.WriteString(`{"type":"result","is_error":false,"result":"hello"}`)
	case "stream":
		os.Stdout.WriteString(`{"type":"system","subtype":"init"}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hmm"}}}
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello "}}}
not json
{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"you"}}}
{"type":"result","is_error":false,"result":"Hello you"}
{"type":"system","subtype":"late"}`)
	case "limit":
		os.Stdout.WriteString(`{"type":"result","is_error":true,"result":"You've hit your limit"}`)
		return 1
	case "login":
		os.Stdout.WriteString(`{"type":"result","is_error":true,"result":"Not logged in · Please run /login"}`)
		return 1
	case "crash":
		os.Stderr.WriteString("something broke")
		return 3
	case "hang":
		time.Sleep(time.Minute)
	}
	return 0
}

func fakeClient(t *testing.T, mode string) *Client {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return &Client{Bin: exe, Dir: t.TempDir(), Env: append(os.Environ(), "FAKE_CLAUDE="+mode)}
}

func TestJSON(t *testing.T) {
	var got struct{ Said string }
	if err := fakeClient(t, "json").JSON(t.Context(), Request{Prompt: "hi"}, &got); err != nil || got.Said != "hi" {
		t.Errorf("got %+v, %v", got, err)
	}
	if err := fakeClient(t, "noshape").JSON(t.Context(), Request{}, &got); err == nil {
		t.Error("an answer without the shape should be an error")
	}
}

func TestStream(t *testing.T) {
	var b strings.Builder
	got, err := fakeClient(t, "stream").Stream(t.Context(), Request{}, &b)
	if err != nil || got != "Hello you" || b.String() != "Hello you" {
		t.Errorf("got %q and wrote %q, %v", got, b.String(), err)
	}
}

func TestFailures(t *testing.T) {
	for mode, want := range map[string]error{"limit": ErrLimit, "login": ErrSignedOut} {
		if err := fakeClient(t, mode).JSON(t.Context(), Request{}, nil); !errors.Is(err, want) {
			t.Errorf("%s from JSON: got %v", mode, err)
		}
		if _, err := fakeClient(t, mode).Stream(t.Context(), Request{}, io.Discard); !errors.Is(err, want) {
			t.Errorf("%s from Stream: got %v", mode, err)
		}
	}
	if err := fakeClient(t, "crash").JSON(t.Context(), Request{}, nil); err == nil || !strings.Contains(err.Error(), "something broke") {
		t.Errorf("got %v", err)
	}
	c := &Client{Bin: "no-such-program-here"}
	if err := c.JSON(t.Context(), Request{}, nil); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("got %v", err)
	}
}

func TestStopping(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := fakeClient(t, "hang").Stream(ctx, Request{}, io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Errorf("got %v after %s", err, time.Since(start))
	}
}

func TestOnlyTheNeededToolsAreAllowed(t *testing.T) {
	tools := func(r Request) string {
		a := (&Client{}).args(r)
		return a[slices.Index(a, "--tools")+1]
	}
	if got := tools(Request{}); got != "" {
		t.Errorf("a plain message should have no tools, got %q", got)
	}
	if got := tools(Request{WebSearch: true}); got != "WebSearch" {
		t.Errorf("got %q", got)
	}
	if got := tools(Request{ReadDir: "x"}); got != "Read" {
		t.Errorf("got %q", got)
	}
}

func TestEnvironLeavesOutAPIKeys(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "x")
	for _, kv := range Environ() {
		if strings.HasPrefix(kv, "ANTHROPIC_API_KEY=") {
			t.Error("the API key was passed on")
		}
	}
}
