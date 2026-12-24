package mcp

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/regexcache"
	"github.com/kang-sw/devenv/internal/wsbufio"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fsBasenameMatcher includes positive alternatives and rejects every exclusion.
type fsBasenameMatcher struct {
	includes []*regexp.Regexp
	excludes []*regexp.Regexp
}

func (m *fsBasenameMatcher) MatchString(name string) bool {
	included := len(m.includes) == 0
	for _, re := range m.includes {
		if re.MatchString(name) {
			included = true
			break
		}
	}
	if !included {
		return false
	}
	for _, re := range m.excludes {
		if re.MatchString(name) {
			return false
		}
	}
	return true
}

// compileFSBasenameMatcher splits unescaped top-level commas. Class escapes
// retain the platform-specific filepath.Match convention of fsBasenamePattern.
func compileFSBasenameMatcher(glob string) (*fsBasenameMatcher, error) {
	m := &fsBasenameMatcher{}
	if glob == "" {
		return m, nil
	}
	add := func(clause string, afterComma, beforeComma bool) error {
		if afterComma {
			clause = strings.TrimLeft(clause, " ")
		}
		// Only separator padding is optional. A space escaped by an odd
		// backslash run belongs to the filename, even immediately before a comma.
		for beforeComma && strings.HasSuffix(clause, " ") {
			slashes := 0
			for i := len(clause) - 2; i >= 0 && clause[i] == '\\'; i-- {
				slashes++
			}
			if slashes%2 != 0 {
				break
			}
			clause = clause[:len(clause)-1]
		}
		exclude := strings.HasPrefix(clause, "!")
		if exclude {
			clause = clause[1:]
		}
		if strings.Trim(clause, " ") == "" && (exclude || afterComma || beforeComma) {
			return fmt.Errorf("bad glob %q: empty clause", glob)
		}
		re, err := fsBasenamePattern(clause)
		if err != nil {
			return err
		}
		if exclude {
			m.excludes = append(m.excludes, re)
		} else {
			m.includes = append(m.includes, re)
		}
		return nil
	}
	start, depth := 0, 0
	inClass := false
	for i := 0; i < len(glob); i++ {
		if glob[i] == '\\' && (!inClass || filepath.Separator != '\\') && i+1 < len(glob) {
			i++
			continue
		}
		if inClass {
			if glob[i] == ']' {
				inClass = false
			}
			continue
		}
		switch glob[i] {
		case '[':
			inClass = true
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				if err := add(glob[start:i], start > 0, true); err != nil {
					return nil, err
				}
				start = i + 1
			}
		}
	}
	if err := add(glob[start:], start > 0, false); err != nil {
		return nil, err
	}
	return m, nil
}

// fsGrepGlobMatcher matches scoped clauses relative to the search directory.
type fsGrepGlobClause struct {
	re   *regexp.Regexp
	path bool
}
type fsGrepGlobMatcher struct {
	includes, excludes []fsGrepGlobClause
	prunes             []*regexp.Regexp
}

func (c fsGrepGlobClause) match(rel string) bool {
	if !c.path {
		rel = filepath.Base(rel)
	}
	return c.re.MatchString(rel)
}
func (m *fsGrepGlobMatcher) MatchString(rel string) bool {
	for _, c := range m.excludes {
		if c.match(rel) {
			return false
		}
	}
	if len(m.includes) == 0 {
		return true
	}
	for _, c := range m.includes {
		if c.match(rel) {
			return true
		}
	}
	return false
}
func (m *fsGrepGlobMatcher) pruneDir(rel string) bool {
	for _, re := range m.prunes {
		if re.MatchString(rel + "/") {
			return true
		}
	}
	return false
}

func compileFSGrepGlobMatcher(glob string) (*fsGrepGlobMatcher, error) {
	m := &fsGrepGlobMatcher{}
	if glob == "" {
		return m, nil
	}
	add := func(clause string, afterComma, beforeComma bool) error {
		if afterComma {
			clause = strings.TrimLeft(clause, " ")
		}
		// Only separator padding is optional. A space escaped by an odd
		// backslash run belongs to the filename, even immediately before a comma.
		for beforeComma && strings.HasSuffix(clause, " ") {
			slashes := 0
			for i := len(clause) - 2; i >= 0 && clause[i] == '\\'; i-- {
				slashes++
			}
			if slashes%2 != 0 {
				break
			}
			clause = clause[:len(clause)-1]
		}
		exclude := strings.HasPrefix(clause, "!")
		if exclude {
			clause = clause[1:]
		}
		if strings.Trim(clause, " ") == "" && (exclude || afterComma || beforeComma) {
			return fmt.Errorf("bad glob %q: empty clause", glob)
		}
		pathClause := strings.Contains(clause, "/")
		recursive := false
		var re *regexp.Regexp
		var err error
		if pathClause {
			for strings.HasPrefix(clause, "/") || strings.HasPrefix(clause, "./") {
				clause = strings.TrimPrefix(strings.TrimPrefix(clause, "./"), "/")
			}
			if strings.HasSuffix(clause, "/") {
				clause += "**"
			}
			// Only a whole recursive suffix guarantees exclusion of every descendant.
			recursive = strings.HasSuffix(clause, "/**") && !strings.HasSuffix(strings.TrimSuffix(clause, "/**"), "\\")
			re, err = fsPathPattern(clause, true)
		} else {
			re, err = fsBasenamePattern(clause)
		}
		if err != nil {
			return err
		}
		if exclude {
			m.excludes = append(m.excludes, fsGrepGlobClause{re, pathClause})
			if recursive {
				m.prunes = append(m.prunes, re)
			}
		} else {
			m.includes = append(m.includes, fsGrepGlobClause{re, pathClause})
		}
		return nil
	}
	start, depth := 0, 0
	inClass := false
	for i := 0; i < len(glob); i++ {
		if glob[i] == '\\' && (!inClass || filepath.Separator != '\\') && i+1 < len(glob) {
			i++
			continue
		}
		if inClass {
			if glob[i] == ']' {
				inClass = false
			}
			continue
		}
		switch glob[i] {
		case '[':
			inClass = true
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				if err := add(glob[start:i], start > 0, true); err != nil {
					return nil, err
				}
				start = i + 1
			}
		}
	}
	if err := add(glob[start:], start > 0, false); err != nil {
		return nil, err
	}
	return m, nil
}

// fsBasenamePattern compiles once per scan; an empty glob passes every name.
func fsBasenamePattern(glob string) (*regexp.Regexp, error) {
	if glob == "" {
		glob = "*"
	}
	// Translate filepath.Match classes before the Git-ignore compiler sees them:
	// its RE2 escapes (such as \s) have different meanings inside classes.
	var pattern strings.Builder
	for i := 0; i < len(glob); i++ {
		if glob[i] == '\\' && filepath.Separator != '\\' && i+1 < len(glob) {
			pattern.WriteString(glob[i : i+2])
			i++
		} else if glob[i] == '[' {
			start := i
			i++
			var class strings.Builder
			class.WriteByte('[')
			if i < len(glob) && glob[i] == '^' {
				class.WriteByte('^')
				i++
			}
			for i < len(glob) && glob[i] != ']' {
				escaped := glob[i] == '\\' && filepath.Separator != '\\'
				if escaped {
					i++
					if i == len(glob) {
						break
					}
				}
				r, size := utf8.DecodeRuneInString(glob[i:])
				if r == '-' && !escaped {
					class.WriteByte('-')
				} else if r < utf8.RuneSelf {
					fmt.Fprintf(&class, "\\x%02x", r)
				} else {
					class.WriteRune(r)
				}
				i += size
			}
			if i == len(glob) {
				return nil, fmt.Errorf("bad glob %q: unclosed character class", glob)
			}
			if _, err := filepath.Match(glob[start:i+1], ""); err != nil {
				return nil, fmt.Errorf("bad glob %q: %w", glob, err)
			}
			class.WriteByte(']')
			pattern.WriteString(class.String())
		} else {
			pattern.WriteByte(glob[i])
		}
	}
	re, err := fsPathPattern(pattern.String(), true)
	if err != nil {
		return nil, fmt.Errorf("bad glob %q: %w", glob, err)
	}
	return re, nil
}

// fsDisplayPath is path as a reply names it: relative to root when beneath
// it, else as given.
func fsDisplayPath(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return path
}

// fsGrep searches file or directory path for lines matching the regular
// expression pattern, in files whose name passes glob, and returns them as
// path:line:text with one-based line numbers. A directory walk (fsWalk)
// skips .git directories, symlinked directories and binary files, and
// stops at the scan caps: entries visited, files opened, bytes read.
func fsGrep(root, path, pattern, glob string, options ...fsGrepOptions) (string, error) {
	matcher, globErr := compileFSGrepGlobMatcher(glob)
	if globErr != nil {
		return "", globErr
	}

	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	re, err := regexcache.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("bad pattern: %v", err)
	}
	var o fsGrepOptions
	if len(options) > 0 {
		o = options[0]
	}
	protection := newFSProtection(o.guard)
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	out := o.limits.reply()
	matches, skippedBinary, skippedLarge := 0, 0, 0
	walk := &fsWalkOptions{respectIgnore: true, protection: protection, pruneDir: matcher.pruneDir}
	allowGitSearch := o.allowGitSearch
	stop := ""
	searchFile := func(file string, size int64) error {
		if walk.checkTime(file) {
			return fs.SkipAll
		}
		if size > fsGrepFileBytes {
			skippedLarge++
			return nil
		}
		if walk.files >= fsGrepMaxFiles {
			walk.halt("files", file)
			stop = walk.stop
			return fs.SkipAll
		}
		if walk.bytes >= fsGrepScanBytes {
			walk.halt("bytes", file)
			stop = walk.stop
			return fs.SkipAll
		}
		f, err := os.Open(file)
		if err != nil {
			return nil
		}
		defer f.Close()
		if _, err := fsCheckOpened(f, protection); err != nil {
			if file == path || errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
				return err
			}
			return nil
		}
		walk.files++
		// The bytes actually read count, not the size stat saw nor what
		// the search consumed: a file that grows while it is read stops at
		// what is left, and the reader's read-ahead (a binary file's sniff
		// reads a whole buffer) is charged as read.
		budget := fsGrepScanBytes - walk.bytes
		limited := &io.LimitedReader{R: f, N: budget}
		defer func() { walk.bytes += budget - limited.N }()
		reader := wsbufio.GetReader(limited)
		defer wsbufio.PutReader(reader)
		head, _ := reader.Peek(fsBinarySniff)
		if fsIsBinary(head) {
			skippedBinary++
			return nil
		}
		name := fsDisplayPath(root, file)
		lineNo := 0
		for {
			if walk.checkTime(file) {
				return fs.SkipAll
			}
			line, err := reader.ReadString('\n')
			if err != nil && limited.N == 0 && fsMoreToRead(f) {
				// Cut at the scan budget: a partial last line is not
				// searched.
				walk.halt("bytes", file)
				stop = walk.stop
				return fs.SkipAll
			}
			if line == "" && err != nil {
				return nil
			}
			lineNo++
			text := strings.TrimRight(line, "\r\n")
			if re.MatchString(text) {
				if matches == fsGrepMaxMatches {
					stop = fmt.Sprintf("stopped at %d matches", fsGrepMaxMatches)
					return fs.SkipAll
				}
				if !out.add(fmt.Sprintf("%s:%d:%s", name, lineNo, o.limits.cut(text)), fsGrepReserve(walk, path)) {
					if o.limits.inDo {
						return o.limits.budget.Exceeded("fs.grep", -1, fsGrepNarrowing)
					}
					stop = fmt.Sprintf("stopped at the %d-byte reply budget after %d matches", fsResultBudget, matches)
					return fs.SkipAll
				}
				matches++
			}
			if err != nil {
				return nil
			}
		}
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file or directory", path)
		}
		if err := searchFile(path, info.Size()); err != nil && !errors.Is(err, fs.SkipAll) {
			return "", err
		}
		if skippedBinary > 0 {
			return "", fmt.Errorf("%s is a binary file; fs.grep searches text files only", path)
		}
	} else {
		walkErr := fsWalk(path, protection, func(p string, d fs.DirEntry) error {
			if !d.Type().IsRegular() || !matcher.MatchString(fsGrepRelative(path, p)) {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			return searchFile(p, fi.Size())
		}, func() { stop = walk.stop }, walk)
		if walkErr != nil && !errors.Is(walkErr, fs.SkipAll) {
			return "", walkErr
		}
	}
	if walk.stop != "" {
		stop = walk.grepNotice(path, true, allowGitSearch)
	}
	if matches == 0 && walk.stop != "" {
		out.b.WriteString("no matches before the scan stopped.\n")
	}
	if matches == 0 && stop == "" {
		out.b.WriteString("no matches.\n")
	}
	var notes []string
	if stop != "" {
		notes = append(notes, "truncated: "+stop)
	}
	if skippedBinary > 0 {
		notes = append(notes, fmt.Sprintf("%d binary files skipped", skippedBinary))
	}
	if skippedLarge > 0 {
		notes = append(notes, fmt.Sprintf("%d files over %s skipped", skippedLarge, fsSize(fsGrepFileBytes)))
	}
	if len(notes) > 0 {
		fmt.Fprintf(&out.b, "[%s]\n", strings.Join(notes, "; "))
	}
	return o.limits.fit("fs.grep", out.b.String(), fsGrepNarrowing)
}
