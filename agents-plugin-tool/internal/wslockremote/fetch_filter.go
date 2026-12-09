package wslockremote

import (
	"path"
	"strings"
)

// FetchFilters configures optional server-side tar_pull Includes and Excludes
// globs. When Includes is non-empty at least one pattern must match either
// the fetch-relative or workspace-relative path; Excludes always wins when both
// match.
type FetchFilters struct {
	Includes []string
	Excludes []string
}

// Validate checks Includes and Excludes with profile pattern validation.
func (f FetchFilters) Validate() error {
	if err := ValidateFetchPatterns(f.Includes, "fetch_includes"); err != nil {
		return err
	}
	return ValidateFetchPatterns(f.Excludes, "fetch_excludes")
}

// Empty reports whether neither Includes nor Excludes has any patterns.
func (f FetchFilters) Empty() bool {
	return len(f.Includes) == 0 && len(f.Excludes) == 0
}

// Match reports whether a non-directory entry satisfies FetchFilters, checking
// both relInFetch (path relative to the fetched root) and relInWork (path
// relative to the workspace root).
func (f FetchFilters) Match(relInFetch, relInWork string) bool {
	if len(f.Includes) > 0 && !matchAnyFetchPattern(f.Includes, relInFetch, relInWork) {
		return false
	}
	if len(f.Excludes) > 0 && matchAnyFetchPattern(f.Excludes, relInFetch, relInWork) {
		return false
	}
	return true
}

func matchAnyFetchPattern(patterns []string, relInFetch, relInWork string) bool {
	for _, pat := range patterns {
		if matchFetchPattern(pat, relInFetch) || matchFetchPattern(pat, relInWork) {
			return true
		}
	}
	return false
}

func matchFetchPattern(pattern, rel string) bool {
	if rel == "" {
		return false
	}
	rel = strings.ReplaceAll(rel, `\`, `/`)
	p := strings.ReplaceAll(pattern, `\`, `/`)
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return false
	}
	if strings.Contains(p, "/") {
		return matchSegments(strings.Split(p, "/"), strings.Split(rel, "/"))
	}
	ok, err := path.Match(p, path.Base(rel))
	return err == nil && ok
}

func filterTarPullEntries(fetchRoot string, entries []entry, filters FetchFilters) []entry {
	if filters.Empty() || len(entries) == 0 {
		return entries
	}
	matched := make(map[string]bool)
	keepDir := make(map[string]bool)
	prefix := fetchRoot + "/"
	for _, e := range entries {
		if e.Type == "dir" {
			continue
		}
		subRel := strings.TrimPrefix(e.Path, prefix)
		if !filters.Match(subRel, e.Path) {
			continue
		}
		matched[e.Path] = true
		for parent := path.Dir(e.Path); parent != "."; parent = path.Dir(parent) {
			keepDir[parent] = true
		}
	}
	out := make([]entry, 0, len(entries))
	for _, e := range entries {
		if e.Type == "dir" {
			if e.Path == fetchRoot || keepDir[e.Path] {
				out = append(out, e)
			}
			continue
		}
		if matched[e.Path] {
			out = append(out, e)
		}
	}
	return out
}
