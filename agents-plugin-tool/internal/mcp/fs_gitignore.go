package mcp

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"regexp/syntax"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/regexcache"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// fsPathPattern compiles slash-separated globs. Only a whole ** segment
// crosses directories; brace alternatives are deliberately single-level.
func fsPathPattern(pattern string, braces bool) (*regexp.Regexp, error) {
	var compile func(string, bool) (string, error)
	compile = func(s string, allowBraces bool) (string, error) {
		var b strings.Builder
		for i := 0; i < len(s); {
			switch s[i] {
			case '\\':
				if i+1 == len(s) {
					return "", errors.New("trailing escape")
				}
				b.WriteString(regexp.QuoteMeta(s[i+1 : i+2]))
				i += 2
			case '*':
				end := i + 1
				for end < len(s) && s[end] == '*' {
					end++
				}
				if end-i == 2 && (i == 0 || s[i-1] == '/') && (end == len(s) || s[end] == '/') {
					if end < len(s) {
						b.WriteString("(?:[^/]+/)*")
						end++
					} else {
						b.WriteString("(?s:.*)")
					}
				} else {
					b.WriteString("[^/]*")
				}
				i = end
			case '?':
				b.WriteString("[^/]")
				i++
			case '[':
				end := i + 1
				if end < len(s) && (s[end] == '!' || s[end] == '^') {
					end++
				}
				if end < len(s) && s[end] == ']' {
					end++
				}
				for end < len(s) && s[end] != ']' {
					end++
				}
				if end == len(s) {
					return "", errors.New("unclosed character class")
				}
				cls := s[i+1 : end]
				if strings.Contains(cls, "/") {
					return "", errors.New("slash in character class")
				}
				if strings.HasPrefix(cls, "!") {
					cls = "^" + cls[1:]
				}
				// A negated class must still never cross a path separator.
				if strings.HasPrefix(cls, "^") {
					cls = "^/" + cls[1:]
				}
				if strings.HasPrefix(cls, "]") {
					cls = "\\]" + cls[1:]
				}
				class, err := syntax.Parse("["+cls+"]", syntax.Perl)
				if err != nil {
					return "", err
				}
				if class.Op == syntax.OpCharClass {
					var ranges []rune
					for j := 0; j < len(class.Rune); j += 2 {
						lo, hi := class.Rune[j], class.Rune[j+1]
						if lo <= '/' && hi >= '/' {
							if lo < '/' {
								ranges = append(ranges, lo, '/'-1)
							}
							if hi > '/' {
								ranges = append(ranges, '/'+1, hi)
							}
						} else {
							ranges = append(ranges, lo, hi)
						}
					}
					class.Rune = ranges
				}
				b.WriteString(class.String())
				i = end + 1
			case '{':
				if !braces {
					b.WriteString(regexp.QuoteMeta("{"))
					i++
					continue
				}
				if !allowBraces {
					return "", errors.New("nested brace alternation is unsupported")
				}
				end := strings.IndexByte(s[i+1:], '}')
				if end < 0 {
					return "", errors.New("unclosed brace alternation")
				}
				end += i + 1
				parts := strings.Split(s[i+1:end], ",")
				if len(parts) < 2 {
					return "", errors.New("brace alternation needs a comma")
				}
				b.WriteString("(?:")
				for n, p := range parts {
					if n > 0 {
						b.WriteByte('|')
					}
					part, err := compile(p, false)
					if err != nil {
						return "", err
					}
					b.WriteString(part)
				}
				b.WriteByte(')')
				i = end + 1
			case '}':
				if !braces {
					b.WriteString(regexp.QuoteMeta("}"))
					i++
					continue
				}
				return "", errors.New("unexpected closing brace")
			default:
				b.WriteString(regexp.QuoteMeta(s[i : i+1]))
				i++
			}
		}
		return b.String(), nil
	}
	body, err := compile(pattern, braces)
	if err != nil {
		return nil, err
	}
	return regexcache.Compile("^(?:" + body + ")$")
}

// fsPathPatternMaxDepth counts the maximum separators in the compiled glob.
// Using the compiler's expression keeps escapes, classes and alternatives in
// sync with matching. Zero means unbounded (or an unknown expression).
func fsPathPatternMaxDepth(pattern *regexp.Regexp) int {
	re, err := syntax.Parse(pattern.String(), syntax.Perl)
	if err != nil {
		return 0
	}
	var separators func(*syntax.Regexp) int
	separators = func(r *syntax.Regexp) int {
		switch r.Op {
		case syntax.OpEmptyMatch, syntax.OpBeginText, syntax.OpEndText, syntax.OpNoMatch:
			return 0
		case syntax.OpLiteral:
			return strings.Count(string(r.Rune), "/")
		case syntax.OpCharClass:
			for i := 0; i < len(r.Rune); i += 2 {
				if r.Rune[i] <= '/' && '/' <= r.Rune[i+1] {
					return 1
				}
			}
			return 0
		case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
			return 1
		case syntax.OpCapture, syntax.OpQuest:
			return separators(r.Sub[0])
		case syntax.OpStar, syntax.OpPlus, syntax.OpRepeat:
			n := separators(r.Sub[0])
			if n < 0 {
				return -1
			}
			if r.Op != syntax.OpRepeat || r.Max < 0 {
				if n > 0 {
					return -1
				}
				return 0
			}
			return n * r.Max
		case syntax.OpConcat, syntax.OpAlternate:
			total := 0
			for _, sub := range r.Sub {
				n := separators(sub)
				if n < 0 {
					return -1
				}
				if r.Op == syntax.OpAlternate {
					total = max(total, n)
				} else {
					total += n
				}
			}
			return total
		default:
			return -1
		}
	}
	n := separators(re)
	if n < 0 {
		return 0
	}
	return n + 1
}

type fsIgnoreRule struct {
	scope                       string
	pattern                     *regexp.Regexp
	basename, directory, negate bool
}

func fsIgnoreParse(scope, text string) []fsIgnoreRule {
	var rules []fsIgnoreRule
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		// An escaped trailing space is significant. Keep its escape for the glob compiler.
		for strings.HasSuffix(line, " ") {
			n := len(line) - 2
			for n >= 0 && line[n] == '\\' {
				n--
			}
			if (len(line)-2-n)%2 == 1 {
				break
			}
			line = line[:len(line)-1]
		}
		if line == "" || line[0] == '#' {
			continue
		}
		rule := fsIgnoreRule{scope: scope}
		if line[0] == '!' {
			rule.negate = true
			line = line[1:]
		}
		rule.directory = strings.HasSuffix(line, "/")
		line = strings.TrimSuffix(line, "/")
		anchored := strings.HasPrefix(line, "/")
		line = strings.TrimPrefix(line, "/")
		rule.basename = !anchored && !strings.Contains(line, "/")
		if line == "" {
			continue
		}
		re, err := fsPathPattern(line, false)
		if err != nil {
			continue
		}
		rule.pattern = re
		rules = append(rules, rule)
	}
	return rules
}

// fsIgnored reports whether rules ignore path. Callers pass rules grouped
// in contiguous runs by scope (initialIgnore appends ancestor scopes in
// order, the walk appends each directory's rules last), so matching groups
// by run preserves last-match-wins order across nested scopes while
// computing filepath.Rel at most once per scope, lazily: directory-only
// rules on a non-directory never pay for Rel, slash conversion happens
// only for path (non-basename) rules, and filepath.Base is computed at
// most once. The Rel containment check still runs for basename groups, so
// a nested scope never leaks into a sibling. A run whose scope does not
// contain path is skipped entirely.
func fsIgnored(rules []fsIgnoreRule, path string, isDir bool) bool {
	ignored := false
	var base string
	baseDone := false
	for i := 0; i < len(rules); {
		j := i + 1
		for j < len(rules) && rules[j].scope == rules[i].scope {
			j++
		}
		relDone := false
		rel, slash := "", ""
		slashDone := false
		for _, r := range rules[i:j] {
			if r.directory && !isDir {
				continue
			}
			if !relDone {
				relDone = true
				var err error
				rel, err = filepath.Rel(r.scope, path)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					break
				}
			}
			var subject string
			if r.basename {
				if !baseDone {
					base, baseDone = filepath.Base(path), true
				}
				subject = base
			} else {
				if !slashDone {
					slash, slashDone = filepath.ToSlash(rel), true
				}
				subject = slash
			}
			if r.pattern.MatchString(subject) {
				ignored = !r.negate
			}
		}
		i = j
	}
	return ignored
}

// Counters are shared with grep's content reads. Ignore inputs are type-5
// project files, read at most once per visited scope during an action.
type fsWalkOptions struct {
	pruneDir func(rel string) bool
	// maxDepth bounds glob descent; zero preserves unrestricted traversal.
	maxDepth                   int
	protectionErr              error
	deadline                   time.Time
	now                        func() time.Time
	respectIgnore, directories bool
	files                      int
	bytes                      int64
	entries                    int
	stop                       string
	reason, frontier           string
	protection                 *fsProtection
	// ignoreCache, when non-nil, replaces the process-wide ignore-rule
	// cache for this action's reads; tests inject an isolated cache.
	ignoreCache *fsIgnoreCache
}

func (o *fsWalkOptions) readIgnore(path string) []fsIgnoreRule {
	return o.readIgnoreRules(path, filepath.Dir(path))
}

// readIgnoreInput reads one ignore input under the action's protection and
// budgets. Uncached callers (the .git gitdir pointer and commondir files)
// keep using it directly; cacheable inputs go through readIgnoreRules.
func (o *fsWalkOptions) readIgnoreInput(path string, maxBytes int64) []byte {
	data, _, _ := o.readIgnoreInputMeta(path, maxBytes)
	return data
}

// readIgnoreInputMeta is readIgnoreInput plus the opened file's FileInfo
// and whether the read fully succeeded. Every guard and counter is charged
// exactly as before, on every call: deadline and name-denial checks first,
// then the files/bytes caps, the initial regular-file check, the open
// charge, fsCheckOpened on the opened handle, the per-file size cap, and
// the bounded read with its truncation check. full is true only when the
// returned bytes are the file's complete contents as read through those
// guards; denied, failed, oversized and truncated reads report false and
// no bytes, so callers must never serve or admit cached rules for them.
// The returned FileInfo comes from the opened handle (fsCheckOpened), not
// a path-based Stat.
func (o *fsWalkOptions) readIgnoreInputMeta(path string, maxBytes int64) ([]byte, os.FileInfo, bool) {
	return o.readIgnoreInputProtected(path, maxBytes, o.protection, false)
}

func (o *fsWalkOptions) readIgnoreInputProtected(path string, maxBytes int64, protection *fsProtection, metadata bool) ([]byte, os.FileInfo, bool) {
	frontier := path
	if metadata {
		frontier = fsWalkReach(o.protection).root
	}
	if o.checkTime(frontier) || protection.DeniesName(path) {
		return nil, nil, false
	}
	if o.files >= fsGrepMaxFiles {
		o.halt("files", frontier)
		return nil, nil, false
	}
	if o.bytes >= fsGrepScanBytes {
		o.halt("bytes", frontier)
		return nil, nil, false
	}
	if fsWalkReach(o.protection) != nil {
		if err := protection.CheckPath(path); err != nil {
			if errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
				o.protectionErr = err
			}
			return nil, nil, false
		}
		if metadata && !fsReadMetadataPath(path) {
			return nil, nil, false
		}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, false
	}
	defer f.Close()
	o.files++
	o.entries++
	if o.entries > fsGrepScanEntries {
		o.halt("entries", frontier)
		return nil, nil, false
	}
	info, err = fsCheckOpened(f, protection)
	if errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
		o.protectionErr = err
		return nil, nil, false
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, nil, false
	}
	if metadata {
		lookup := fsHandlePath
		if reach := fsWalkReach(o.protection); reach != nil && reach.handlePath != nil {
			lookup = reach.handlePath
		}
		opened, ok := lookup(f)
		if !ok || !fsReadSamePathOrShort(path, opened) || !fsReadMetadataPath(path) {
			return nil, nil, false
		}
	}
	remaining := fsGrepScanBytes - o.bytes
	data, readErr := io.ReadAll(io.LimitReader(f, min(maxBytes+1, remaining)))
	o.bytes += int64(len(data))
	if o.bytes >= fsGrepScanBytes {
		o.halt("bytes", frontier)
	}
	if readErr != nil || int64(len(data)) > maxBytes || info.Size() > int64(len(data)) {
		return nil, nil, false
	}
	return data, info, true
}

func (o *fsWalkOptions) initialIgnore(base string) ([]fsIgnoreRule, bool) {
	discoveryBase, boundary := base, ""
	reach := fsWalkReach(o.protection)
	if reach != nil {
		if err := o.protection.CheckPath(base); err != nil {
			o.protectionErr = err
			return nil, false
		}
		real, ok := fsReadPhysicalPath(base)
		if !ok {
			return nil, false
		}
		discoveryBase = real
		if canonical := fsReadShortPathCanonical(real); canonical != "" && reach.contains(canonical) {
			discoveryBase = canonical
		}
		boundary = reach.admittedRoot(discoveryBase)
		if boundary == "" || !reach.contains(base) {
			// Artifacts have no admittedRoot. Bound discovery to the contiguous
			// admitted artifact subtree without probing its unadmitted parent.
			boundary = discoveryBase
			if reach.contains(base) && reach.contains(discoveryBase) {
				for parent := filepath.Dir(boundary); parent != boundary && reach.contains(parent); parent = filepath.Dir(boundary) {
					boundary = parent
				}
			}
		}
	}
	repo := ""
	var marker os.FileInfo
	for dir := discoveryBase; ; dir = filepath.Dir(dir) {
		if o.checkTime(dir) {
			return nil, false
		}
		gitPath := filepath.Join(dir, ".git")
		if reach != nil {
			if err := o.protection.CheckPath(gitPath); err != nil {
				if errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
					o.protectionErr = err
				}
				break
			}
		}
		if info, err := os.Lstat(gitPath); err == nil {
			repo, marker = dir, info
			break
		}
		if dir == boundary || fsReadSamePath(dir, boundary) || filepath.Dir(dir) == dir {
			break
		}
	}
	if repo == "" {
		if reach == nil {
			return nil, false
		}
		repo = boundary
	}
	gitPath := filepath.Join(repo, ".git")
	exclude := ""
	var rules []fsIgnoreRule
	if marker != nil && marker.IsDir() {
		exclude = filepath.Join(gitPath, "info", "exclude")
	} else if marker != nil {
		text := strings.TrimSpace(string(o.readIgnoreInput(gitPath, 1<<20)))
		if strings.HasPrefix(text, "gitdir:") {
			pointer := strings.TrimSpace(strings.TrimPrefix(text, "gitdir:"))
			if reach != nil {
				rules = o.linkedIgnore(repo, gitPath, pointer, repo)
			} else {
				gitDir := fsResolvePath(repo, pointer)
				common := strings.TrimSpace(string(o.readIgnoreInput(filepath.Join(gitDir, "commondir"), 1<<20)))
				if common != "" {
					exclude = filepath.Join(fsResolvePath(gitDir, common), "info", "exclude")
				}
			}
		}
	}
	if exclude != "" {
		rules = o.readIgnoreRules(exclude, repo)
	}
	rel, _ := filepath.Rel(repo, discoveryBase)
	dir := repo
	for _, segment := range strings.Split(rel, string(filepath.Separator)) {
		if dir == discoveryBase || fsReadSamePath(dir, discoveryBase) {
			break
		}
		rules = append(rules, o.readIgnoreRules(filepath.Join(dir, ".gitignore"), dir)...)
		dir = filepath.Join(dir, segment)
		if fsIgnored(rules, dir, true) {
			return rules, true
		}
	}
	return rules, false
}
