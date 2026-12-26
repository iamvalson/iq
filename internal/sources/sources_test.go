package sources

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamvalson/iq/internal/store"
)

// Built from two halves so that secret scanners do not flag this file.
var fakeToken = "ghp_" + strings.Repeat("a1B2", 9)

func TestProjectReadsCodeAndSkipsSecrets(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"main.go":              "package main\r\n\r\nconst t = \"" + fakeToken + "\"\r\n",
		"pkg/a.go":             "package pkg",
		".env":                 "PASSWORD=hunter2",
		".env.local":           "PASSWORD=hunter2",
		"prod.env":             "PASSWORD=hunter2",
		"server.pem":           "hunter2",
		"id_rsa":               "hunter2",
		"credentials.json":     "hunter2",
		"db-secrets.yaml":      "hunter2",
		"terraform.tfvars":     "hunter2",
		".git/config":          "hunter2",
		"node_modules/x/i.js":  "hunter2",
		"picture.png":          "a\x00hunter2",
		"big.txt":              strings.Repeat("x", maxFile+1),
		"internal/password.go": "package internal // checks a password",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Project(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"=== main.go\n1\tpackage main\n", "=== pkg/a.go", "=== internal/password.go", "[hidden by IQ]", "too large to include: big.txt"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, bad := range []string{"hunter2", fakeToken} {
		if strings.Contains(got, bad) {
			t.Errorf("leaked %q", bad)
		}
	}
}

func TestProjectWithNothingToRead(t *testing.T) {
	if got, err := Project(t.TempDir()); err != nil || got != "" {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := Project(filepath.Join(t.TempDir(), "missing")); !os.IsNotExist(err) {
		t.Errorf("got %v", err)
	}
}

func TestRedactPrivateKey(t *testing.T) {
	begin, end := "-----BEGIN RSA PRIVATE"+" KEY-----", "-----END RSA PRIVATE"+" KEY-----"
	if got := Redact("a\n" + begin + "\nabc\n" + end + "\nb"); got != "a\n[hidden by IQ]\nb" {
		t.Errorf("got %q", got)
	}
	if got := Redact(begin + "\nabc"); strings.Contains(got, "abc") {
		t.Errorf("an unfinished key leaked: %q", got)
	}
}

func TestCleanGitHub(t *testing.T) {
	for in, want := range map[string]string{"octocat": "octocat", "@octocat": "octocat", "https://github.com/octocat/": "octocat"} {
		if got, err := CleanGitHub(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "a/b", "../x", "a b", "x?y"} {
		if _, err := CleanGitHub(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func testWeb(t *testing.T) (*Web, string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/users/octocat/repos", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"name":"mine","language":"Go","pushed_at":"2026-01-02T00:00:00Z"},{"name":"copied","fork":true}]`))
	})
	mux.HandleFunc("/ok", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/oembed", func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Query().Get("url"), "real") {
			http.Error(w, "no", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"title":"The real title"}`))
	})
	s := httptest.NewTLSServer(mux)
	t.Cleanup(s.Close)
	return &Web{Client: s.Client(), GitHubAPI: s.URL, OEmbed: s.URL + "/oembed"}, s.URL
}

func TestGitHub(t *testing.T) {
	w, _ := testWeb(t)
	got, err := w.GitHub(t.Context(), "octocat")
	if err != nil || !strings.Contains(got, "mine | Go") || strings.Contains(got, "copied") {
		t.Errorf("got %q, %v", got, err)
	}
	if _, err := w.GitHub(t.Context(), "nobody"); err == nil {
		t.Error("an unknown user should be an error")
	}
}

func TestWorkingLinks(t *testing.T) {
	w, base := testWeb(t)
	got := w.WorkingLinks(t.Context(), []store.Link{
		{Kind: "watch", Title: "Guess", URL: "https://www.youtube.com/watch?v=real"},
		{Kind: "watch", Title: "Made up", URL: "https://www.youtube.com/watch?v=fake"},
		{Kind: "read", Title: "Good", URL: base + "/ok"},
		{Kind: "read", Title: "Gone", URL: base + "/gone"},
		{Kind: "read", Title: "Not safe", URL: "http://example.com"},
	}, "ports")
	if len(got) != 2 || got[0].Title != "The real title" || got[1].Title != "Good" {
		t.Errorf("unexpected links: %+v", got)
	}
	got = w.WorkingLinks(t.Context(), nil, "tcp ports")
	if len(got) != 1 || !strings.Contains(got[0].URL, "search_query=tcp+ports") {
		t.Errorf("expected a search link: %+v", got)
	}
}
