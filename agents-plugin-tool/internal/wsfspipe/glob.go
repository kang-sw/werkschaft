package wsfspipe

import (
	"context"
	"errors"
	"io/fs"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"mvdan.cc/sh/v3/pattern"
)

// shellPathAppend intentionally does not clean, even for link/.. . All
// filesystem work is delegated to VFS, including directory-only checks.
func shellPathAppend(base, leaf string) string {
	if base == "" {
		return leaf
	}
	if strings.HasSuffix(base, "/") {
		return base + leaf
	}
	return base + "/" + leaf
}

func globField(ctx context.Context, vfs VFS, pat, literal string) ([]string, error) {
	if !pattern.HasMeta(pat, 0) {
		return []string{literal}, nil
	}
	// Windows shell paths are normalized before VFS sees them. Preserve the
	// pattern's backslash quote escapes rather than treating them as separators.
	if runtime.GOOS == "windows" && len(pat) >= 2 && pat[0] == '/' && driveLetter(pat[1]) &&
		(len(pat) == 2 || pat[2] == '/') {
		pat = strings.ToUpper(pat[1:2]) + ":" + pat[2:]
		if len(pat) == 2 {
			pat += "/"
		}
	}
	parts := strings.Split(pat, "/")
	if len(parts) > maxGlobDepth {
		return nil, errors.New("pipeline glob exceeds depth limit")
	}
	matches := []string{""}
	if parts[0] == "" {
		matches[0] = "/"
		parts = parts[1:]
	} else if runtime.GOOS == "windows" && len(parts[0]) == 2 && parts[0][1] == ':' {
		matches[0] = parts[0] + "/"
		parts = parts[1:]
	}
	for index, part := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var next []string
		bytes := 0
		add := func(value string) error {
			bytes += len(value)
			if len(next) >= maxGlobMatches || bytes > maxExpandedBytes {
				return errors.New("pipeline glob exceeds match limit")
			}
			next = append(next, value)
			return nil
		}
		meta := pattern.HasMeta(part, 0)
		var matcher *regexp.Regexp
		if meta {
			expr, err := pattern.Regexp(part, pattern.Filenames|pattern.EntireString|pattern.NoGlobStar)
			if err != nil {
				return nil, errors.New("invalid pipeline glob")
			}
			matcher, err = regexp.Compile(expr)
			if err != nil {
				return nil, errors.New("invalid pipeline glob")
			}
		}
		for _, prefix := range matches {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if !meta {
				candidate := shellPathAppend(prefix, unescapePattern(part))
				if part == "" && candidate == "" {
					candidate = "."
				}
				if index == len(parts)-1 {
					info, err := vfs.Stat(candidate)
					if err != nil {
						if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
							continue
						}
						return nil, err
					}
					if part == "" && !info.IsDir() {
						continue
					}
				}
				if err := add(candidate); err != nil {
					return nil, err
				}
				continue
			}
			dir := prefix
			if dir == "" {
				dir = "."
			}
			entries, err := vfs.ReadDir(dir)
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrInvalid) {
					continue
				}
				return nil, err
			}
			for _, entry := range entries {
				if !matcher.MatchString(entry.Name) || strings.HasPrefix(entry.Name, ".") && !strings.HasPrefix(part, ".") {
					continue
				}
				if err := add(shellPathAppend(prefix, entry.Name)); err != nil {
					return nil, err
				}
			}
		}
		matches = next
	}
	if len(matches) == 0 {
		return []string{literal}, nil
	}
	sort.Strings(matches)
	return matches, nil
}
