package wsclaudeimport

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrInvalidSource    = errors.New("invalid transcript source")
	ErrSourceNotFound   = errors.New("transcript source not found")
	ErrSourceTooLarge   = errors.New("transcript source too large")
	ErrAmbiguousSession = errors.New("ambiguous transcript session")
	sessionIDPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)
)

func ValidateSourceFile(path string) (canonical string, info os.FileInfo, err error) {
	if !filepath.IsAbs(path) {
		return "", nil, ErrInvalidSource
	}
	canonical, err = fsys.EvalSymlinks(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = ErrSourceNotFound
		}
		return
	}
	if !strings.EqualFold(filepath.Ext(canonical), ".jsonl") {
		return "", nil, ErrInvalidSource
	}
	info, err = fsys.Stat(canonical)
	if err != nil {
		return
	}
	if !info.Mode().IsRegular() {
		return "", nil, ErrInvalidSource
	}
	if info.Size() > MaxSourceBytes {
		return "", nil, ErrSourceTooLarge
	}
	return
}
func ResolveSessionID(roots, preferredDirs []string, id string) (string, error) {
	if !sessionIDPattern.MatchString(id) {
		return "", ErrInvalidSource
	}
	var canonicalRoots []string
	for _, r := range roots {
		if c, e := fsys.EvalSymlinks(r); e == nil {
			canonicalRoots = append(canonicalRoots, c)
		}
	}
	check := func(dir string) (string, error) {
		c, err := fsys.EvalSymlinks(filepath.Join(dir, id+".jsonl"))
		if err != nil {
			return "", ErrSourceNotFound
		}
		allowed := false
		for _, r := range canonicalRoots {
			if beneath(r, c) {
				allowed = true
			}
		}
		if !allowed {
			return "", ErrInvalidSource
		}
		c, _, err = ValidateSourceFile(c)
		return c, err
	}
	for _, d := range preferredDirs {
		c, e := check(d)
		if e == nil {
			return c, nil
		}
		if e == ErrSourceTooLarge {
			return "", e
		}
	}
	matches := map[string]string{}
	for _, r := range canonicalRoots {
		entries, _ := fsys.ReadDir(r)
		for _, e := range entries {
			d := filepath.Join(r, e.Name())
			st, err := fsys.Stat(d)
			if err != nil || !st.IsDir() {
				continue
			}
			c, err := check(d)
			if err == ErrSourceTooLarge {
				return "", err
			}
			if err == nil {
				matches[pathKey(c)] = c
			}
		}
	}
	if len(matches) > 1 {
		return "", ErrAmbiguousSession
	}
	for _, c := range matches {
		return c, nil
	}
	return "", ErrSourceNotFound
}
