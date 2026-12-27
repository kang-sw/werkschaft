package wsrationale

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// stemRE is the ticket-stem scanner, new to this tool and deliberately NOT the
// six-authoring-category form. The category segment is any lowercase word,
// because closed inventory is immutable and history names stems in retired
// categories (workset, todo, design, perf, test, idea) that commits still
// mention. See the ticket Record model note: this form recognizes ~52% of
// stem-naming commits against ~45% for the six-category form.
var stemRE = regexp.MustCompile(`\b\d{6}-[a-z]+-[a-z0-9]+(?:-[a-z0-9]+)*\b`)

// extractStems returns the distinct ticket stems named in a block of text, in
// first-seen order. The stems alias text.
func extractStems(text string) []string {
	if !mayNameStem(text) {
		return nil
	}
	matches := stemRE.FindAllString(text, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// mayNameStem reports whether text holds six digits, a dash and a lowercase
// letter, which every stemRE match starts with. Most commit bodies hold none,
// so this spares them the regexp.
func mayNameStem(text string) bool {
	for i := 6; i+1 < len(text); i++ {
		dash := strings.IndexByte(text[i:], '-')
		if dash < 0 {
			return false
		}
		i += dash
		if i+1 < len(text) && 'a' <= text[i+1] && text[i+1] <= 'z' && allDigits(text[i-6:i]) {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// hasGlobMeta reports whether a pattern carries any glob metacharacter. A
// pattern with none is a segment-prefix match (see matchPath); a pattern with
// any is a full segment-wise glob.
func hasGlobMeta(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

// validateGlob rejects a syntactically invalid glob so a bad pattern is an
// error, not a silent empty result. `**` is validated by collapsing it to a
// single `*` before delegating to path.Match's syntax check.
func validateGlob(pattern string) error {
	patterns, err := expandBraces(pattern)
	if err != nil {
		return err
	}
	for _, expanded := range patterns {
		if err := validatePlainGlob(expanded); err != nil {
			return err
		}
	}
	return nil
}

func validatePlainGlob(pattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return fmt.Errorf("path glob may not be empty")
	}
	if !hasGlobMeta(pattern) {
		return nil
	}
	probe := strings.ReplaceAll(pattern, "**", "*")
	for _, seg := range strings.Split(probe, "/") {
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("invalid path glob %q: %w", pattern, err)
		}
	}
	return nil
}

func matchSegmentPrefix(prefix, p string) bool {
	if prefix == "" {
		return p == ""
	}
	if len(p) < len(prefix) || !strings.HasPrefix(p, prefix) {
		return false
	}
	return len(p) == len(prefix) || p[len(prefix)] == '/'
}

// matchPath reports whether a repo-relative path matches one glob pattern.
// A metacharacter-free pattern is a leading segment-prefix match
// (`internal/mcp` matches `internal/mcp/server.go`). A pattern with `*`/`**`
// is a whole-path segment-wise match where `*` stays within one segment and
// `**` spans zero or more segments.
func matchPath(pattern, p string) bool {
	patterns, err := expandBraces(pattern)
	if err != nil {
		return false
	}
	for _, expanded := range patterns {
		if matchPlainPath(expanded, p) {
			return true
		}
	}
	return false
}

func matchPlainPath(pattern, p string) bool {
	pattern = strings.Trim(pattern, "/")
	p = strings.Trim(p, "/")
	if !hasGlobMeta(pattern) {
		return matchSegmentPrefix(pattern, p)
	}
	return matchSegments(strings.Split(pattern, "/"), strings.Split(p, "/"))
}

type compiledGlob struct {
	trimmed       string
	hasMeta       bool
	segs          []string
	literalPrefix string
	hasDoubleStar bool
}

func compileGlobs(patterns []string) []compiledGlob {
	if len(patterns) == 0 {
		return nil
	}
	var out []compiledGlob
	for _, pattern := range patterns {
		expanded, err := expandBraces(pattern)
		if err != nil {
			// validateOptions rejects invalid patterns before assembly. Keep this
			// helper fail-closed for its package-local callers as well.
			continue
		}
		for _, pattern := range expanded {
			out = append(out, compileGlob(pattern))
		}
	}
	return out
}

func compileGlob(pattern string) compiledGlob {
	trimmed := strings.Trim(pattern, "/")
	g := compiledGlob{
		trimmed: trimmed,
		hasMeta: hasGlobMeta(trimmed),
	}
	if g.hasMeta {
		g.segs = strings.Split(trimmed, "/")
		var prefixSegs []string
		for _, seg := range g.segs {
			if seg == "**" {
				g.hasDoubleStar = true
			}
		}
		for _, seg := range g.segs {
			if hasGlobMeta(seg) {
				break
			}
			prefixSegs = append(prefixSegs, seg)
		}
		if len(prefixSegs) > 0 {
			g.literalPrefix = strings.Join(prefixSegs, "/")
		}
	}
	return g
}

func (g compiledGlob) match(p string) bool {
	p = strings.Trim(p, "/")
	if !g.hasMeta {
		return matchSegmentPrefix(g.trimmed, p)
	}
	if g.literalPrefix != "" && !matchSegmentPrefix(g.literalPrefix, p) {
		return false
	}
	if !g.hasDoubleStar {
		if p == "" {
			return len(g.segs) == 1 && matchSegments(g.segs, []string{""})
		}
		if strings.Count(p, "/")+1 != len(g.segs) {
			return false
		}
	}
	return matchSegments(g.segs, strings.Split(p, "/"))
}

func matchAnyCompiled(globs []compiledGlob, paths []string) bool {
	for _, g := range globs {
		for _, p := range paths {
			if g.match(p) {
				return true
			}
		}
	}
	return false
}

// matchSegments matches segment lists with `**` spanning zero or more segments.
func matchSegments(pat, seg []string) bool {
	if len(pat) == 0 {
		return len(seg) == 0
	}
	if pat[0] == "**" {
		// `**` matches zero or more path segments.
		for i := 0; i <= len(seg); i++ {
			if matchSegments(pat[1:], seg[i:]) {
				return true
			}
		}
		return false
	}
	if len(seg) == 0 {
		return false
	}
	if ok, _ := path.Match(pat[0], seg[0]); !ok {
		return false
	}
	return matchSegments(pat[1:], seg[1:])
}

// matchAnyGlob reports whether any of the given paths matches any of the
// patterns.
func matchAnyGlob(patterns, paths []string) bool {
	for _, pattern := range patterns {
		for _, p := range paths {
			if matchPath(pattern, p) {
				return true
			}
		}
	}
	return false
}

// expandBraces bounds both recursion and the Cartesian product. Escapes and
// character classes retain path.Match semantics, including literal braces.
func expandBraces(pattern string) ([]string, error) {
	const cap = 64
	var expand func(string, int) ([]string, error)
	expand = func(p string, depth int) ([]string, error) {
		if depth > 16 {
			return nil, fmt.Errorf("path glob brace nesting exceeds 16")
		}
		start, level, class := -1, 0, false
		var parts []string
		part := 0
		for i := 0; i < len(p); i++ {
			if p[i] == '\\' {
				i++
				continue
			}
			if p[i] == '[' {
				class = true
			}
			if p[i] == ']' {
				class = false
				continue
			}
			if class {
				continue
			}
			switch p[i] {
			case '{':
				if level == 0 {
					start = i
					part = i + 1
				}
				level++
				if level > 16 {
					return nil, fmt.Errorf("path glob brace nesting exceeds 16")
				}
			case ',':
				if level == 1 {
					parts = append(parts, p[part:i])
					part = i + 1
				}
			case '}':
				if level == 0 {
					return nil, fmt.Errorf("unbalanced path glob braces")
				}
				level--
				if level != 0 {
					continue
				}
				parts = append(parts, p[part:i])
				if len(parts) < 2 {
					return nil, fmt.Errorf("path glob braces require alternatives")
				}
				var out []string
				for _, option := range parts {
					if option == "" {
						return nil, fmt.Errorf("empty path glob brace alternative")
					}
					expanded, err := expand(p[:start]+option+p[i+1:], depth+1)
					if err != nil {
						return nil, err
					}
					if len(out)+len(expanded) > cap {
						return nil, fmt.Errorf("path glob brace expansion exceeds 64 patterns")
					}
					out = append(out, expanded...)
				}
				return out, nil
			}
		}
		if level != 0 {
			return nil, fmt.Errorf("unbalanced path glob braces")
		}
		return []string{p}, nil
	}
	return expand(pattern, 0)
}

// scanPathspecs selects a superset of matching paths. Text ranking needs the
// global corpus. Complex globs use a literal prefix or fall back to a global
// scan; user syntax is never interpreted as Git magic. Ticket records still
// inherit matching paths from the selected commits in buildRecords.
func scanPathspecs(opts Options) []string {
	if len(tokenize(opts.Query)) > 0 {
		return nil
	}
	var specs []string
	for _, g := range compileGlobs(opts.Paths) {
		prefix := g.trimmed
		if g.hasMeta {
			prefix = g.literalPrefix
		}
		if prefix == "" || strings.ContainsRune(prefix, 0) || strings.ContainsRune(prefix, 92) {
			return nil
		}
		// Git normalizes dot and empty segments, unlike the post-scan matcher.
		for _, seg := range strings.Split(prefix, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return nil
			}
		}
		specs = append(specs, literalPathspecMagic+prefix)
	}
	return specs
}

// literalPathspecMagic makes Git take the rest of a pathspec literally and
// relative to the repository root.
const literalPathspecMagic = ":(top,literal)"

// pathspecLiteralPrefixes returns the path prefixes behind scanPathspecs'
// result. Every path that the query's globs match has one of them as a
// leading segment prefix (matchSegmentPrefix). None means no restriction.
func pathspecLiteralPrefixes(pathspecs []string) []string {
	if len(pathspecs) == 0 {
		return nil
	}
	prefixes := make([]string, len(pathspecs))
	for i, spec := range pathspecs {
		prefixes[i] = strings.TrimPrefix(spec, literalPathspecMagic)
	}
	return prefixes
}
