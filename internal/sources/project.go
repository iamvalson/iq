// Package sources gathers what IQ is allowed to see: the learner's project
// folder, public GitHub profile and lesson links.
package sources

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxFile  = 40 << 10
	maxTotal = 120 << 10
)

var skipDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true, "bin": true,
	"target": true, "obj": true, "venv": true, "__pycache__": true,
}

var lockFiles = map[string]bool{
	"go.sum": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true, "cargo.lock": true, "uv.lock": true,
}

// Files that usually hold passwords or keys. They are never opened.
var secretName = regexp.MustCompile(`(?i)^(\.env.*|.*\.(env|pem|key|p12|pfx|jks|keystore|kdbx|tfstate|tfvars)|id_(rsa|dsa|ecdsa|ed25519).*|\.?(npmrc|netrc|pypirc|htpasswd|git-credentials)|.*(credential|secret|password)s?.*\.(json|ya?ml|toml|txt|ini|cfg|conf|properties)|service-account.*\.json)$`)

// Text that looks like a real key, in case one was pasted into the code.
var secretText = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)` +
	`|\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{40,}|sk-[A-Za-z0-9_-]{20,}|xox[abprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|eyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})`)

// Redact hides anything that looks like a key.
func Redact(s string) string { return secretText.ReplaceAllString(s, "[hidden by IQ]") }

// Project returns the text files in dir with line numbers, ready to send to
// Claude. It skips secrets, hidden folders, links and large or binary files.
// The result is empty when there is nothing to read.
func Project(dir string) (string, error) {
	var b strings.Builder
	var skipped []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if strings.HasPrefix(name, ".") || skipDirs[strings.ToLower(name)] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || secretName.MatchString(name) || lockFiles[strings.ToLower(name)] {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxFile {
			skipped = append(skipped, rel)
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			return nil
		}
		if b.Len()+len(data) > maxTotal {
			skipped = append(skipped, rel)
			return nil
		}
		fmt.Fprintf(&b, "=== %s\n", rel)
		text := strings.ReplaceAll(Redact(string(data)), "\r\n", "\n")
		for i, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
			fmt.Fprintf(&b, "%d\t%s\n", i+1, line)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(skipped) > 0 {
		fmt.Fprintf(&b, "=== too large to include: %s\n", strings.Join(skipped, ", "))
	}
	return b.String(), nil
}
