package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/iamvalson/iq/internal/store"
)

// Web makes the few online requests IQ needs besides Claude.
type Web struct {
	Client    *http.Client
	GitHubAPI string
	OEmbed    string
}

// NewWeb returns a Web that talks to the real services.
func NewWeb() *Web {
	return &Web{
		Client:    &http.Client{Timeout: 12 * time.Second},
		GitHubAPI: "https://api.github.com",
		OEmbed:    "https://www.youtube.com/oembed",
	}
}

func (w *Web) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; iq-cli)")
	return w.Client.Do(req)
}

var gitHubUser = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)

// CleanGitHub accepts a username, @username or profile link and returns the
// username.
func CleanGitHub(s string) (string, error) {
	s = strings.TrimSpace(s)
	for _, p := range []string{"https://", "http://", "www.", "github.com/", "@"} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimSuffix(s, "/")
	if !gitHubUser.MatchString(s) {
		return "", fmt.Errorf("%q does not look like a GitHub username", s)
	}
	return s, nil
}

// GitHub describes a user's public repositories in plain text.
func (w *Web) GitHub(ctx context.Context, user string) (string, error) {
	user, err := CleanGitHub(user)
	if err != nil {
		return "", err
	}
	resp, err := w.get(ctx, w.GitHubAPI+"/users/"+user+"/repos?sort=pushed&per_page=50")
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", fmt.Errorf("there is no GitHub user called %q", user)
	default:
		return "", fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var repos []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Language    string `json:"language"`
		Fork        bool   `json:"fork"`
		Size        int    `json:"size"`
		PushedAt    string `json:"pushed_at"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&repos); err != nil {
		return "", fmt.Errorf("reading GitHub's answer: %w", err)
	}
	var b strings.Builder
	for _, r := range repos {
		if r.Fork {
			continue
		}
		fmt.Fprintf(&b, "- %s | %s | %d KB | last push %.10s | %s\n", r.Name, r.Language, r.Size, r.PushedAt, r.Description)
	}
	if b.Len() == 0 {
		return "No public repositories of their own.", nil
	}
	return b.String(), nil
}

func isYouTube(host string) bool {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	return host == "youtube.com" || host == "youtu.be" || host == "m.youtube.com"
}

var errDead = errors.New("link does not work")

func (w *Web) checkLink(ctx context.Context, l store.Link) (store.Link, error) {
	u, err := url.Parse(l.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return l, errDead
	}
	target, video := l.URL, isYouTube(u.Host)
	if video {
		// YouTube answers 200 even for videos that do not exist, so ask its
		// oEmbed service, which does not.
		target = w.OEmbed + "?format=json&url=" + url.QueryEscape(l.URL)
	}
	resp, err := w.get(ctx, target)
	if err != nil {
		return l, errDead
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return l, errDead
	}
	if video {
		var v struct {
			Title string `json:"title"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v) == nil && v.Title != "" {
			l.Title = v.Title
		}
	}
	return l, nil
}

// WorkingLinks opens every link and keeps the ones that work. When no video is
// left it adds a YouTube search for the topic, which always works.
func (w *Web) WorkingLinks(ctx context.Context, links []store.Link, topic string) []store.Link {
	ok := make([]*store.Link, len(links))
	var wg sync.WaitGroup
	for i, l := range links {
		wg.Go(func() {
			if good, err := w.checkLink(ctx, l); err == nil {
				ok[i] = &good
			}
		})
	}
	wg.Wait()
	var out []store.Link
	hasVideo := false
	for _, l := range ok {
		if l != nil {
			out = append(out, *l)
			hasVideo = hasVideo || l.Kind == "watch"
		}
	}
	if !hasVideo {
		out = append([]store.Link{{
			Kind:  "watch",
			Title: "Pick a short video: " + topic,
			URL:   "https://www.youtube.com/results?search_query=" + url.QueryEscape(topic+" explained"),
		}}, out...)
	}
	return out
}
