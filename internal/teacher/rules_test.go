package teacher

import (
	"io"
	"strings"
	"testing"
)

func TestLimitQuestions(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"no question", "Start here. Then run it.", "Start here. Then run it."},
		{"one is kept", "Look at line 9. What happens if the site hangs?", "Look at line 9. What happens if the site hangs?"},
		{"second is dropped", "What is a port? Which one? Read this.", "What is a port? Read this."},
		{"new lines stay", "Ready?\nReally?\nGo.", "Ready?\n\nGo."},
		{"code is left alone", "Why?\n    x := a ? b\nWhy?", "Why?\n    x := a ? b"},
		{"address with a question mark", "Ok? Open https://a.dev/?q=1 now.", "Ok? Open https://a.dev/?q=1 now."},
		{"dots inside words", "Use http.Client in Go 1.27 now.", "Use http.Client in Go 1.27 now."},
		{"other letters", "Café – ok? Déjà vu? Fin.", "Café – ok? Fin."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := LimitQuestions(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestQuestionFilterGivesTheSameResultInAnyPieces(t *testing.T) {
	in := "First? Second? Third.\n    code ? here\nFourth? End – done."
	want := LimitQuestions(in)
	for size := 1; size < len(in); size++ {
		var b strings.Builder
		f := &questionFilter{w: &b}
		for i := 0; i < len(in); i += size {
			if _, err := io.WriteString(f, in[i:min(i+size, len(in))]); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if b.String() != want || f.kept.String() != want {
			t.Fatalf("pieces of %d: got %q, want %q", size, b.String(), want)
		}
	}
}

func TestParseRun(t *testing.T) {
	for _, ok := range []string{"go run .", "go test ./...", "python main.py", "npm test"} {
		if _, err := ParseRun(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "rm -rf .", "powershell x", "go run . && del x", "go run . | more", `python -c "x"`, "go run $HOME", "./go run ."} {
		if _, err := ParseRun(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}
