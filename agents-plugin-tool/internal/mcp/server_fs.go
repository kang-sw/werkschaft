package mcp

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsbufio"
	"github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// server_fs.go is the fs.* read tools a cutover Codex session reads with in
// place of its shell: fs.read, fs.grep, fs.list and fs.glob. They are read-only and
// run without approval in every session mode. Their reach matches Codex's
// native read-only sandbox: a relative
// path resolves beneath the session's root and an absolute path is read as
// given. The provider credential store and its filesystem aliases are denied.
//
// Text replies are bounded by fsResultBudget, with what was cut said in
// the reply. Opt-in JSON replies have their own bounds and the same scan caps.
const (
	// fsResultBudget bounds one reply's text.
	fsResultBudget = 4096
	// fsReadDefaultLines and fsReadMaxLines bound fs.read's returned lines.
	fsReadDefaultLines = 200
	fsReadMaxLines     = 2000
	// fsLineBytes bounds one returned line; a longer one is cut.
	fsLineBytes = 512
	// fsGrepMaxMatches bounds fs.grep's returned matches.
	fsGrepMaxMatches = 100
	// fsListMaxEntries bounds fs.list's returned entries.
	fsListMaxEntries = 500
	// fsBinarySniff is the head a NUL byte in marks a binary file.
	fsBinarySniff = 8192
)

// The scan caps bound the work behind a reply. Variables only so tests can
// exercise them at small sizes; nothing else changes them.
var (
	// fsReadScanBytes bounds the bytes fs.read reads to reach and return
	// its lines.
	fsReadScanBytes int64 = 64 << 20
	// fsGrepMaxFiles and fsGrepScanBytes bound fs.grep's scan: files
	// opened and bytes read across them.
	fsGrepMaxFiles        = 10000
	fsGrepScanBytes int64 = 256 << 20
	// fsGrepScanEntries bounds the directory entries fs.grep's walk visits,
	// whatever its glob or the files' sizes let through.
	fsGrepScanEntries = 100000
	// fsGrepFileBytes skips a file larger than this.
	fsGrepFileBytes int64 = 8 << 20
	// fsListScanEntries bounds the directory entries fs.list reads.
	fsListScanEntries = 10000
)

// errFSBinary is fs.read's refusal of a binary file.
var errFSBinary = errors.New("binary file (a NUL byte in its first 8 KiB); fs.read reads text files and PNG/JPEG/GIF/WebP images")

// callFS runs the admitted fs.* read tools for a bound session.
func (s *Server) callFS(id json.RawMessage, name string, args, meta map[string]any) response {
	var root string
	var entry sessionEntry
	var err error
	if hosted, ok := s.hostedSessionEntry(); ok && hosted.companionRole == CompanionRoleRigStudio {
		// The connection binding alone names a Rig Studio pack root.
		root, entry = hosted.root, hosted
	} else {
		root, entry, err = s.resolveToolRootEntry(args, meta)
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	raw, _ := args["path"].(string)
	if name == "fs.glob" && raw == "" {
		raw = "."
	}
	if strings.TrimSpace(raw) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: path is required", name))
	}
	path := fsResolvePath(root, raw)
	grepRoot := root
	if entry.companionRole == CompanionRoleRigStudio {
		path, err = fsResolveRigStudioPath(root, raw, false)
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
		}
		if eval, err := filepath.EvalSymlinks(filepath.Clean(root)); err == nil {
			grepRoot = eval
		}
	}
	var importDenied func(string) bool
	if name == "fs.read" || name == "fs.grep" {
		key, _ := args["session_key"].(string)
		importDenied = s.fsImportDenied(key)
		if importDenied(path) {
			return toolTextResponse(id, "", errors.New("session-private import files are protected"))
		}
	}
	glob, _ := args["glob"].(string)
	if glob != "" {
		compile := func(g string) error {
			if name == "fs.grep" {
				_, err := compileFSGrepGlobMatcher(g)
				return err
			}
			_, err := compileFSBasenameMatcher(g)
			return err
		}
		if err := compile(glob); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: bad glob %q: %v", name, glob, err))
		}
	}
	var text string
	switch name {
	case "fs.read":
		if image, handled := s.readFSImage(id, path, args); handled {
			return image
		}
		if format, _ := args["format"].(string); format == "json" {
			values := []int{0, 0, 0, 65536}
			for i, key := range []string{"offset", "byte_offset", "limit", "max_bytes"} {
				values[i], err = exactIntegerArgument(args, key, values[i])
				if err != nil {
					break
				}
			}
			if err == nil {
				text, err = fsReadJSON(path, values[0], values[1], values[2], values[3])
			}
		} else if _, hasByteOffset := args["byte_offset"]; hasByteOffset {
			err = errors.New(`byte_offset and max_bytes require format: "json"`)
		} else if _, hasMaxBytes := args["max_bytes"]; hasMaxBytes {
			err = errors.New(`byte_offset and max_bytes require format: "json"`)
		} else {
			text, err = fsRead(path, intFromArgument(args["offset"], 0), intFromArgument(args["limit"], fsReadDefaultLines))
		}
	case "fs.grep":
		pattern, _ := args["pattern"].(string)
		advanced := false
		for _, key := range []string{"mode", "before", "after", "case_insensitive", "literal", "respect_gitignore", "offset", "limit", "format"} {
			if _, ok := args[key]; ok {
				advanced = true
				break
			}
		}
		if !advanced {
			text, err = fsGrep(grepRoot, path, pattern, glob, fsGrepOptions{denied: importDenied, allowGitSearch: s.toolAllowed(gitSearchTool)})
			break
		}
		o := fsGrepOptions{denied: importDenied}
		o.mode, _ = args["mode"].(string)
		o.insensitive, _ = args["case_insensitive"].(bool)
		o.literal, _ = args["literal"].(bool)
		o.respectIgnore = true
		if value, ok := args["respect_gitignore"].(bool); ok {
			o.respectIgnore = value
		}
		o.jsonFormat = args["format"] == "json"
		values := []int{0, 0, 0, fsGrepMaxMatches}
		for i, key := range []string{"before", "after", "offset", "limit"} {
			values[i], err = exactIntegerArgument(args, key, values[i])
			if err != nil {
				break
			}
		}
		if err == nil {
			o.before, o.after, o.offset, o.limit = values[0], values[1], values[2], values[3]
			text, err = fsGrepWithOptions(grepRoot, path, pattern, glob, o, s.toolAllowed(gitSearchTool))
		}
	case "fs.glob":
		pattern, _ := args["pattern"].(string)
		respectIgnore := true
		if value, ok := args["respect_gitignore"].(bool); ok {
			respectIgnore = value
		}
		offset, e := exactIntegerArgument(args, "offset", 0)
		err = e
		if err == nil {
			var limit int
			limit, err = exactIntegerArgument(args, "limit", 200)
			if err == nil {
				text, err = fsGlob(path, pattern, respectIgnore, offset, limit, args["format"] == "json", s.toolAllowed(gitSearchTool))
			}
		}
	case "fs.list":
		if format, _ := args["format"].(string); format == "json" {
			text, err = fsListJSON(path, glob)
		} else {
			text, err = fsList(path, glob)
		}
	default:
		err = fmt.Errorf("unknown fs tool %s", name)
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	return toolTextResponse(id, text, nil)
}

// fsImportDenied scopes immutable import artifacts to their owning session.
// Ordinary paths do no filesystem work here. An ordinary-named symlink outside
// stateDir is consequently outside this defense-in-depth guard; native reads
// are outside the MCP boundary as well.
func (s *Server) fsImportDenied(key string) func(string) bool {
	state, err := s.dashboard.stateDir()
	if err != nil || state == "" {
		return func(string) bool { return false }
	}
	compare := func(path string) string {
		path = filepath.Clean(path)
		if runtime.GOOS == "windows" {
			path = strings.ToLower(path)
		}
		return path
	}
	state = filepath.Clean(state)
	literalState := compare(state)
	owner := ""
	if key != "" {
		owner = compare(s.mailboxReplyID(key))
	}
	under := func(path, base string) bool {
		return path == base || strings.HasPrefix(path, base+string(filepath.Separator))
	}
	denied := func(path, base string) bool {
		if under(path, filepath.Join(base, wsclaudeimport.StagingDirName)) {
			return true
		}
		sessions := filepath.Join(base, "sessions")
		if !under(path, sessions) {
			return false
		}
		rel, err := filepath.Rel(sessions, path)
		if err != nil {
			return false
		}
		parts := strings.Split(rel, string(filepath.Separator))
		return len(parts) == 2 && wsclaudeimport.IsImportFileName(parts[1]) &&
			(owner == "" || parts[0] != owner)
	}
	var canonicalState string
	return func(path string) bool {
		path = filepath.Clean(path)
		name := compare(filepath.Base(path))
		literal := compare(path)
		if !wsclaudeimport.IsImportFileName(name) && !under(literal, literalState) {
			return false
		}
		if denied(literal, literalState) {
			return true
		}
		if canonicalState == "" {
			canonicalState = literalState
			if real, err := filepath.EvalSymlinks(state); err == nil {
				canonicalState = compare(real)
			}
		}
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return denied(compare(real), canonicalState)
		}
		return false
	}
}

// fsResolvePath resolves path: beneath root when relative, as given when
// absolute.
func fsResolvePath(root, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

func fsResolveRigStudioPath(root, raw string, forbidRoot bool) (string, error) {
	// wsfs trims surrounding whitespace before resolving, so a padded path
	// (" ../x") would be judged here and written there; refuse it outright.
	if strings.TrimSpace(raw) == "" || raw != strings.TrimSpace(raw) || strings.ContainsRune(raw, '\x00') || strings.HasPrefix(raw, "~") || strings.Contains(raw, "://") {
		return "", fmt.Errorf("path escapes pack root %s", root)
	}
	if !filepath.IsAbs(raw) && (strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) || filepath.VolumeName(raw) != "") {
		return "", fmt.Errorf("path escapes pack root %s", root)
	}
	realRoot, err := filepath.EvalSymlinks(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("resolve pack root: %w", err)
	}
	realRoot = filepath.Clean(realRoot)
	candidate := fsResolvePath(realRoot, raw)
	if filepath.IsAbs(raw) {
		candidate = filepath.Clean(raw)
	}
	resolved, err := fsEvalWithMissingLeaf(candidate)
	if err != nil {
		return "", fmt.Errorf("path escapes pack root %s: %w", root, err)
	}
	rel, err := filepath.Rel(realRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes pack root %s", root)
	}
	if forbidRoot && rel == "." {
		return "", fmt.Errorf("cannot write pack root directory itself: %s", root)
	}
	return resolved, nil
}

func fsEvalWithMissingLeaf(target string) (string, error) {
	cur := filepath.Clean(target)
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		// A dangling link resolves nowhere yet; a write through it would
		// create its target, wherever that is.
		if info, lerr := os.Lstat(cur); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s is a dangling symlink", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

// fsBudget collects one reply's text up to fsResultBudget bytes.
type fsBudget struct {
	b    strings.Builder
	full bool
}

// add appends line and a newline when it fits, and reports whether it did;
// once a line does not fit, nothing more is added.
func (f *fsBudget) add(line string, reserve int) bool {
	if f.full || f.b.Len()+len(line)+1 > fsResultBudget-reserve {
		f.full = true
		return false
	}
	f.b.WriteString(line)
	f.b.WriteByte('\n')
	return true
}

// fsCutLine is line cut to fsLineBytes on a UTF-8 boundary, marked.
func fsCutLine(line string) string {
	if len(line) <= fsLineBytes {
		return line
	}
	cut := fsLineBytes
	for cut > 0 && cut < len(line) && line[cut]&0xC0 == 0x80 {
		cut--
	}
	return line[:cut] + fmt.Sprintf(" …[line cut at %d of %d bytes]", cut, len(line))
}

// fsIsBinary reports whether head marks a binary file.
func fsIsBinary(head []byte) bool { return bytes.IndexByte(head, 0) >= 0 }

// fsTruncNote is the reserve kept for a reply's closing truncation note.
const fsTruncNote = 160

// fsReadJSONResult carries exact bytes as UTF-8 text and line-relative cursors.
type fsReadJSONResult struct {
	Path           string `json:"path"`
	Content        string `json:"content"`
	Offset         int    `json:"offset"`
	ByteOffset     int    `json:"byte_offset"`
	LinesReturned  int    `json:"lines_returned"`
	TotalLines     int    `json:"total_lines"`
	Truncated      bool   `json:"truncated"`
	NextOffset     *int   `json:"next_offset,omitempty"`
	NextByteOffset *int   `json:"next_byte_offset,omitempty"`
	SHA256         string `json:"sha256"`
}

// fsReadJSON hashes and counts the whole file in one streaming pass. Even an
// oversized line retains only maxBytes+1 candidate bytes, not the whole line.
func fsReadJSON(path string, offset, byteOffset, limit, maxBytes int) (string, error) {
	if offset < 0 {
		return "", errors.New("offset must not be negative")
	}
	if byteOffset < 0 {
		return "", errors.New("byte_offset must not be negative")
	}
	maxBytes = max(1, min(maxBytes, 262144))
	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory; use fs.list", path)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err = fsCheckOpened(f, protection)
	if err != nil {
		return "", err
	}
	scanError := func() error {
		return fmt.Errorf("JSON read requires the full file; exceeds the %s scan cap", fsSize(fsReadScanBytes))
	}
	if info.Size() > fsReadScanBytes {
		return "", scanError()
	}
	hash := sha256.New()
	// The extra byte detects growth beyond the cap after the opened-file stat.
	bounded := &io.LimitedReader{R: f, N: fsReadScanBytes + 1}
	reader := wsbufio.GetReader(io.TeeReader(bounded, hash))
	defer wsbufio.PutReader(reader)
	head, _ := reader.Peek(fsBinarySniff)
	if fsIsBinary(head) {
		return "", errFSBinary
	}
	result := fsReadJSONResult{Path: path, Offset: offset, ByteOffset: byteOffset}
	var out strings.Builder
	var candidate []byte
	lineBytes := 0
	stop := func(line int, resume *int) {
		result.Truncated = true
		result.NextOffset, result.NextByteOffset = &line, resume
	}
	for {
		part, readErr := reader.ReadSlice('\n')
		if bounded.N == 0 {
			return "", scanError()
		}
		start := 0
		if result.TotalLines == offset {
			start = byteOffset
		}
		if result.TotalLines >= offset && !result.Truncated && len(candidate) < maxBytes+1 {
			skip := max(0, start-lineBytes)
			if skip < len(part) {
				n := min(len(part)-skip, maxBytes+1-len(candidate))
				candidate = append(candidate, part[skip:skip+n]...)
			}
		}
		lineBytes += len(part)
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return "", readErr
		}
		if lineBytes > 0 {
			line := result.TotalLines
			result.TotalLines++
			if line == offset {
				if byteOffset >= lineBytes {
					return "", errors.New("byte_offset is outside the requested line")
				}
				if byteOffset > 0 && len(candidate) > 0 && !utf8.RuneStart(candidate[0]) {
					return "", errors.New("byte_offset must be on a UTF-8 rune boundary")
				}
			}
			if line >= offset && !result.Truncated {
				segmentBytes := lineBytes - start
				switch {
				case limit > 0 && result.LinesReturned >= limit:
					stop(line, nil)
				case segmentBytes > maxBytes-out.Len():
					if result.LinesReturned > 0 {
						stop(line, nil)
						break
					}
					cut := maxBytes
					for cut > 0 && !utf8.RuneStart(candidate[cut]) {
						cut--
					}
					if cut == 0 {
						return "", errors.New("max_bytes is too small for the next UTF-8 rune")
					}
					out.Write(candidate[:cut])
					result.LinesReturned++
					resume := start + cut
					stop(line, &resume)
				default:
					out.Write(candidate[:segmentBytes])
					result.LinesReturned++
				}
			}
		}
		lineBytes = 0
		candidate = candidate[:0]
		if readErr != nil {
			break
		}
	}
	if offset >= result.TotalLines && byteOffset != 0 {
		return "", errors.New("byte_offset must be 0 at EOF")
	}
	result.Content = out.String()
	if !utf8.ValidString(result.Content) {
		return "", errors.New("chunk is not valid UTF-8; JSON read requires lossless UTF-8 content")
	}
	result.SHA256 = fmt.Sprintf("%x", hash.Sum(nil))
	encoded, err := json.Marshal(result)
	return string(encoded), err
}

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
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("bad pattern: %v", err)
	}
	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	var out fsBudget
	matches, skippedBinary, skippedLarge := 0, 0, 0
	walk := &fsWalkOptions{respectIgnore: true, protection: protection, pruneDir: matcher.pruneDir}
	allowGitSearch := false
	if len(options) > 0 {
		walk.denied = options[0].denied
		allowGitSearch = options[0].allowGitSearch
	}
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
				if !out.add(fmt.Sprintf("%s:%d:%s", name, lineNo, fsCutLine(text)), fsGrepReserve(walk, path)) {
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
	return out.b.String(), nil
}

func fsCheckOpened(file *os.File, protection *wsdashboard.ProviderCredentialProtection) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if err := protection.CheckOpened(file, info); err != nil {
		return nil, err
	}
	return info, nil
}

// fsMoreToRead reports whether f has a byte past its current offset.
func fsMoreToRead(f *os.File) bool {
	var b [1]byte
	n, _ := f.Read(b[:])
	return n > 0
}

// fsWalkBatch is how many directory entries fsWalk reads at a time; it
// visits each batch in name order.
const fsWalkBatch = 1024

// fsWalk visits the entries beneath directory root breadth first, reading
// each directory fsWalkBatch entries at a time with one directory open at
// once, so the entry cap (fsGrepScanEntries) stops the reading itself: past
// it, capped runs and the walk ends with fs.SkipAll. It descends into real
// directories only (not symlinked ones, nor .git), skips unreadable ones
// below root, and stops early when visit returns fs.SkipAll.
func fsWalk(root string, protection *wsdashboard.ProviderCredentialProtection, visit func(path string, d fs.DirEntry) error, capped func(), options ...*fsWalkOptions) error {
	o := &fsWalkOptions{protection: protection}
	if len(options) > 0 {
		o = options[0]
	}
	type directory struct {
		path  string
		depth int
		rules []fsIgnoreRule
	}
	var rules []fsIgnoreRule
	if o.respectIgnore {
		var excluded bool
		rules, excluded = o.initialIgnore(root)
		if o.protectionErr != nil {
			return o.protectionErr
		}
		if excluded {
			return nil
		}
	}
	queue := []directory{{root, 0, rules}}
	stop := func() error { capped(); return fs.SkipAll }
	for len(queue) > 0 {
		if o.checkTime(queue[0].path) {
			return stop()
		}
		current := queue[0]
		queue = queue[1:]
		dir := current.path
		f, err := os.Open(dir)
		if err != nil {
			if dir == root {
				return err
			}
			continue
		}
		if _, err := fsCheckOpened(f, protection); err != nil {
			f.Close()
			if dir == root || errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
				return err
			}
			continue
		}
		rules := current.rules
		if o.respectIgnore {
			local := o.readIgnore(filepath.Join(dir, ".gitignore"))
			if o.protectionErr != nil {
				f.Close()
				return o.protectionErr
			}
			if len(local) > 0 {
				rules = append(append([]fsIgnoreRule(nil), rules...), local...)
			}
			if o.stop != "" {
				f.Close()
				return stop()
			}
		}
		for {
			if o.checkTime(dir) {
				f.Close()
				return stop()
			}
			entries, err := f.ReadDir(min(fsWalkBatch, max(1, fsGrepScanEntries-o.entries+1)))
			sort.Slice(entries, func(a, b int) bool { return entries[a].Name() < entries[b].Name() })
			for _, e := range entries {
				if o.checkTime(filepath.Join(dir, e.Name())) {
					f.Close()
					return stop()
				}
				o.entries++
				if o.entries > fsGrepScanEntries {
					f.Close()
					o.halt("entries", filepath.Join(dir, e.Name()))
					return stop()
				}
				p := filepath.Join(dir, e.Name())
				if protection.DeniesName(p) || (o.denied != nil && o.denied(p)) {
					continue
				}
				if e.Name() == ".git" && (e.IsDir() || o.directories) {
					continue
				}
				if o.respectIgnore && fsIgnored(rules, p, e.IsDir()) {
					continue
				}
				if e.IsDir() {
					if o.pruneDir != nil && o.pruneDir(fsGrepRelative(root, p)) {
						continue
					}
					if o.maxDepth == 0 || current.depth+1 < o.maxDepth {
						queue = append(queue, directory{p, current.depth + 1, rules})
					}
					if !o.directories {
						continue
					}
				}
				if err := visit(p, e); err != nil {
					f.Close()
					return err
				}
			}
			if err != nil || len(entries) == 0 {
				break
			}
		}
		f.Close()
	}
	return nil
}

// fsList lists directory path's entries whose name passes glob, sorted,
// with a trailing slash on directories.
func fsList(path, glob string) (string, error) {
	matcher, globErr := compileFSBasenameMatcher(glob)
	if globErr != nil {
		return "", globErr
	}

	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory; use fs.read", path)
	}
	dir, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if _, err := fsCheckOpened(dir, protection); err != nil {
		return "", err
	}
	entries, err := dir.ReadDir(fsListScanEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	scanCapped := false
	if len(entries) == fsListScanEntries {
		if more, _ := dir.ReadDir(1); len(more) > 0 {
			scanCapped = true
		}
	}
	var names []string
	for _, e := range entries {
		if !matcher.MatchString(e.Name()) || protection.DeniesName(filepath.Join(path, e.Name())) {
			continue
		}
		name := e.Name()
		if e.IsDir() {
			name += "/"
		} else if e.Type()&fs.ModeSymlink != 0 {
			name += "@"
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var out fsBudget
	shown := 0
	for _, name := range names {
		if shown == fsListMaxEntries || !out.add(name, fsTruncNote) {
			break
		}
		shown++
	}
	if len(names) == 0 {
		out.b.WriteString("no entries.\n")
	}
	var notes []string
	if shown < len(names) {
		notes = append(notes, fmt.Sprintf("truncated: showing %d of %d entries; narrow with glob", shown, len(names)))
	}
	if scanCapped {
		notes = append(notes, fmt.Sprintf("read only the first %d directory entries", fsListScanEntries))
	}
	if len(notes) > 0 {
		fmt.Fprintf(&out.b, "[%s]\n", strings.Join(notes, "; "))
	}
	return out.b.String(), nil
}

// fsListJSON uses the text listing's filters and scan cap. DirEntry.Info
// supplies Lstat metadata, so a symlink's size and mtime describe the link itself.
func fsListJSON(path, glob string) (string, error) {
	matcher, globErr := compileFSBasenameMatcher(glob)
	if globErr != nil {
		return "", globErr
	}

	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory; use fs.read", path)
	}
	dir, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if _, err := fsCheckOpened(dir, protection); err != nil {
		return "", err
	}
	entries, err := dir.ReadDir(fsListScanEntries)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	type entry struct {
		Name      string `json:"name"`
		IsDir     bool   `json:"is_dir"`
		IsSymlink bool   `json:"is_symlink"`
		Size      *int64 `json:"size,omitempty"`
		Mtime     string `json:"mtime,omitempty"`
	}
	result := struct {
		Path      string  `json:"path"`
		Entries   []entry `json:"entries"`
		Truncated bool    `json:"truncated"`
	}{Path: path, Entries: []entry{}}
	if len(entries) == fsListScanEntries {
		more, err := dir.ReadDir(1)
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		result.Truncated = len(more) > 0
	}
	for _, e := range entries {
		if !matcher.MatchString(e.Name()) || protection.DeniesName(filepath.Join(path, e.Name())) {
			continue
		}
		item := entry{Name: e.Name(), IsDir: e.IsDir(), IsSymlink: e.Type()&fs.ModeSymlink != 0}
		if !item.IsDir {
			info, err := e.Info()
			if err != nil {
				return "", err
			}
			size := info.Size()
			item.Size = &size
			item.Mtime = info.ModTime().UTC().Format(time.RFC3339)
		}
		result.Entries = append(result.Entries, item)
	}
	sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Name < result.Entries[j].Name })
	encoded, err := json.Marshal(result)
	return string(encoded), err
}

type fsGlobEntry struct {
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	IsSymlink bool   `json:"is_symlink"`
	Size      *int64 `json:"size,omitempty"`
	Mtime     string `json:"mtime,omitempty"`
}

func fsGlob(path, pattern string, respectIgnore bool, offset, limit int, jsonFormat bool, allowGitSearch ...bool) (string, error) {
	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	re, err := fsPathPattern(pattern, true)
	if err != nil {
		return "", fmt.Errorf("bad pattern: %w", err)
	}
	if offset < 0 {
		return "", errors.New("offset must not be negative")
	}
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, 2000)
	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", path)
	}
	entries := []fsGlobEntry{}
	walk := &fsWalkOptions{respectIgnore: respectIgnore, directories: true, protection: protection, maxDepth: fsPathPatternMaxDepth(re)}
	capped := false
	err = fsWalk(path, protection, func(p string, d fs.DirEntry) error {
		rel, _ := filepath.Rel(path, p)
		rel = filepath.ToSlash(rel)
		if !re.MatchString(rel) {
			return nil
		}
		// Open only regular files or directories, never a device or FIFO. The
		// opened-handle check also hides hard-link aliases of provider credentials.
		if err := protection.CheckPath(p); err != nil {
			return nil
		}
		target, err := os.Stat(p)
		if err == nil && (target.Mode().IsRegular() || target.IsDir()) {
			f, err := os.Open(p)
			if err != nil {
				return nil
			}
			_, err = fsCheckOpened(f, protection)
			f.Close()
			if errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
				return err
			}
			if err != nil {
				return nil
			}
		} else if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		item := fsGlobEntry{Path: rel, IsDir: d.IsDir(), IsSymlink: d.Type()&fs.ModeSymlink != 0}
		if !item.IsDir {
			info, err := d.Info()
			if err != nil {
				return nil
			}
			size := info.Size()
			item.Size = &size
			item.Mtime = info.ModTime().UTC().Format(time.RFC3339)
		}
		entries = append(entries, item)
		return nil
	}, func() { capped = true }, walk)
	if err != nil && !errors.Is(err, fs.SkipAll) {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	start := min(offset, len(entries))
	end := start + min(limit, len(entries)-start)
	result := struct {
		Root         string           `json:"root"`
		Entries      []fsGlobEntry    `json:"entries"`
		Truncated    bool             `json:"truncated"`
		NextOffset   *int             `json:"next_offset,omitempty"`
		ScanStopped  bool             `json:"scan_stopped,omitempty"`
		ScanFrontier string           `json:"scan_frontier,omitempty"`
		ScanStats    *fsGrepScanStats `json:"scan_stats,omitempty"`
		Notes        []string         `json:"notes,omitempty"`
	}{Root: path, Entries: entries[start:end], Truncated: capped || end < len(entries)}
	if walk.stop != "" {
		result.ScanStopped = true
		result.ScanFrontier = fsScanFrontier(path, walk.frontier)
		result.ScanStats = &fsGrepScanStats{walk.bytes, walk.files, walk.entries, walk.reason}
		result.Notes = []string{walk.grepNotice(path, respectIgnore, len(allowGitSearch) > 0 && allowGitSearch[0])}
	}
	if end < len(entries) {
		next := end
		result.NextOffset = &next
	}
	if jsonFormat {
		data, err := json.Marshal(result)
		return string(data), err
	}
	var out fsBudget
	shown := 0
	for _, e := range result.Entries {
		name := e.Path
		if e.IsDir {
			name += "/"
		}
		if !out.add(name, 256) {
			break
		}
		shown++
	}
	if len(result.Entries) == 0 {
		out.add("no matches.", 256)
	}
	if start+shown < len(entries) {
		fmt.Fprintf(&out.b, "[truncated: continue with offset=%d]\n", start+shown)
	}
	if capped {
		fmt.Fprintf(&out.b, "[truncated: %s; narrow the path or pattern]\n", walk.grepNotice(path, respectIgnore, len(allowGitSearch) > 0 && allowGitSearch[0]))
	}
	return out.b.String(), nil
}

type fsGrepOptions struct {
	allowGitSearch                                  bool
	denied                                          func(string) bool
	mode                                            string
	before, after, offset, limit                    int
	insensitive, literal, respectIgnore, jsonFormat bool
}
type fsGrepLine struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}
type fsGrepMatch struct {
	Path   string       `json:"path"`
	Line   int          `json:"line"`
	Text   string       `json:"text"`
	Before []fsGrepLine `json:"before,omitempty"`
	After  []fsGrepLine `json:"after,omitempty"`
}
type fsGrepFile struct {
	Path  string `json:"path"`
	Count *int   `json:"count,omitempty"`
}
type fsGrepResult struct {
	Root         string           `json:"root"`
	Mode         string           `json:"mode"`
	Matches      *[]fsGrepMatch   `json:"matches,omitempty"`
	Files        *[]fsGrepFile    `json:"files,omitempty"`
	Truncated    bool             `json:"truncated"`
	NextOffset   *int             `json:"next_offset,omitempty"`
	Notes        []string         `json:"notes,omitempty"`
	ScanStopped  bool             `json:"scan_stopped,omitempty"`
	ScanFrontier string           `json:"scan_frontier,omitempty"`
	ScanStats    *fsGrepScanStats `json:"scan_stats,omitempty"`
}

func fsGrepWithOptions(root, path, pattern, glob string, o fsGrepOptions, allowGitSearch ...bool) (string, error) {
	matcher, globErr := compileFSGrepGlobMatcher(glob)
	if globErr != nil {
		return "", globErr
	}

	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	if o.literal {
		pattern = regexp.QuoteMeta(pattern)
	}
	if o.insensitive {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("bad pattern: %w", err)
	}
	if o.mode == "" {
		o.mode = "content"
	}
	if o.mode != "content" && o.mode != "files" && o.mode != "count" {
		return "", errors.New("mode must be content, files or count")
	}
	if o.offset < 0 {
		return "", errors.New("offset must not be negative")
	}
	if o.limit <= 0 {
		o.limit = fsGrepMaxMatches
	}
	o.limit = min(o.limit, 1000)
	o.before = max(0, min(o.before, 20))
	o.after = max(0, min(o.after, 20))
	protection := wsdashboard.NewFileCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	walk := &fsWalkOptions{respectIgnore: o.respectIgnore, protection: protection, denied: o.denied, pruneDir: matcher.pruneDir}
	result := fsGrepResult{Root: root, Mode: o.mode}
	matches := []fsGrepMatch{}
	files := []fsGrepFile{}
	if o.mode == "content" {
		result.Matches = &matches
	} else {
		result.Files = &files
	}
	records, skippedBinary, skippedLarge := 0, 0, 0
	more, lineCut := false, false
	cut := func(text string) string {
		n := fsLineBytes
		if o.jsonFormat {
			n = 4096
		}
		if len(text) <= n {
			return text
		}
		end := n
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		lineCut = true
		return text[:end] + fmt.Sprintf(" …[line cut at %d of %d bytes]", end, len(text))
	}
	search := func(file string, size int64) error {
		if walk.checkTime(file) {
			return fs.SkipAll
		}
		if size > fsGrepFileBytes {
			skippedLarge++
			return nil
		}
		if walk.files >= fsGrepMaxFiles {
			walk.halt("files", file)
			return fs.SkipAll
		}
		if walk.bytes >= fsGrepScanBytes {
			walk.halt("bytes", file)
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
		count, lineNo := 0, 0
		history := []fsGrepLine{}
		firstMatch := len(matches)
		for {
			if walk.checkTime(file) {
				break
			}
			line, readErr := reader.ReadString('\n')
			if readErr != nil && limited.N == 0 && fsMoreToRead(f) {
				walk.halt("bytes", file)
				break
			}
			if line == "" && readErr != nil {
				break
			}
			lineNo++
			text := strings.TrimRight(line, "\r\n")
			hit := re.MatchString(text)
			if o.mode == "content" {
				clipped := cut(text)
				// Only the preceding after-lines can still need this line.
				for i := len(matches) - 1; i >= firstMatch; i-- {
					if lineNo-matches[i].Line > o.after {
						break
					}
					matches[i].After = append(matches[i].After, fsGrepLine{Line: lineNo, Text: clipped})
				}
				if hit {
					if records >= o.offset {
						if len(matches) < o.limit {
							m := fsGrepMatch{Path: name, Line: lineNo, Text: clipped}
							m.Before = append([]fsGrepLine(nil), history...)
							matches = append(matches, m)
						} else {
							more = true
						}
					}
					records++
				}
				if o.before > 0 {
					history = append(history, fsGrepLine{Line: lineNo, Text: clipped})
					if len(history) > o.before {
						history = history[1:]
					}
				}
				if more && (len(matches) == 0 || lineNo-matches[len(matches)-1].Line >= o.after) {
					break
				}
			}
			if hit {
				count++
				if o.mode == "files" {
					break
				}
			}
			if readErr != nil {
				break
			}
		}
		if o.mode != "content" && count > 0 {
			if records >= o.offset {
				if len(files) < o.limit {
					item := fsGrepFile{Path: name}
					if o.mode == "count" {
						item.Count = &count
					}
					files = append(files, item)
				} else {
					more = true
				}
			}
			records++
		}
		if more || walk.stop != "" {
			return fs.SkipAll
		}
		return nil
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file or directory", path)
		}
		err = search(path, info.Size())
		if skippedBinary > 0 {
			return "", fmt.Errorf("%s is a binary file; fs.grep searches text files only", path)
		}
	} else {
		err = fsWalk(path, protection, func(p string, d fs.DirEntry) error {
			if !d.Type().IsRegular() || !matcher.MatchString(fsGrepRelative(path, p)) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			return search(p, info.Size())
		}, func() {
			if walk.stop == "" {
				walk.stop = fmt.Sprintf("stopped after visiting %d directory entries; narrow the path or glob", fsGrepScanEntries)
			}
		}, walk)
	}
	if err != nil && !errors.Is(err, fs.SkipAll) {
		return "", err
	}
	if walk.stop != "" {
		result.ScanStopped = true
		result.ScanFrontier = fsScanFrontier(path, walk.frontier)
		result.ScanStats = &fsGrepScanStats{walk.bytes, walk.files, walk.entries, walk.reason}
		result.Notes = append(result.Notes, walk.grepNotice(path, o.respectIgnore, len(allowGitSearch) > 0 && allowGitSearch[0]))
	}
	if skippedBinary > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf("%d binary files skipped", skippedBinary))
	}
	if skippedLarge > 0 {
		result.Notes = append(result.Notes, fmt.Sprintf("%d files over %s skipped", skippedLarge, fsSize(fsGrepFileBytes)))
	}
	if lineCut && o.jsonFormat {
		result.Notes = append(result.Notes, "line text cut at 4096 bytes on a UTF-8 rune boundary")
	}
	result.Truncated = more || walk.stop != ""
	shown := len(matches)
	if o.mode != "content" {
		shown = len(files)
	}
	if more && !result.ScanStopped {
		next := o.offset + shown
		result.NextOffset = &next
	}
	if o.jsonFormat {
		data, err := json.Marshal(result)
		return string(data), err
	}
	var out fsBudget
	emitted := 0
	lastPath, lastLine := "", 0
	contextCut := false
	for _, m := range matches {
		lines := append(append([]fsGrepLine{}, m.Before...), fsGrepLine{Line: m.Line, Text: m.Text})
		lines = append(lines, m.After...)
		render := func(lines []fsGrepLine) string {
			var group strings.Builder
			first := 0
			for first < len(lines) && m.Path == lastPath && lines[first].Line <= lastLine {
				first++
			}
			if first < len(lines) && o.before+o.after > 0 && lastPath != "" && (m.Path != lastPath || lines[first].Line > lastLine+1) {
				group.WriteString("--\n")
			}
			for _, l := range lines[first:] {
				sep := "-"
				if l.Line == m.Line || re.MatchString(l.Text) {
					sep = ":"
				}
				fmt.Fprintf(&group, "%s%s%d%s%s\n", m.Path, sep, l.Line, sep, l.Text)
			}
			return strings.TrimSuffix(group.String(), "\n")
		}
		text := render(lines)
		// Context may exceed a whole text reply. Keep the match reachable
		// and trim the farthest context on the first record; JSON retains it.
		if emitted == 0 {
			for len(text)+1 > fsResultBudget-fsGrepReserve(walk, path) && len(lines) > 1 {
				if m.Line-lines[0].Line >= lines[len(lines)-1].Line-m.Line && lines[0].Line < m.Line {
					lines = lines[1:]
				} else {
					lines = lines[:len(lines)-1]
				}
				contextCut = true
				text = render(lines)
			}
		}
		if text != "" && !out.add(text, fsGrepReserve(walk, path)) {
			more = true
			break
		}
		emitted++
		if len(lines) > 0 {
			lastPath, lastLine = m.Path, lines[len(lines)-1].Line
		}
	}
	for _, f := range files {
		line := f.Path
		if f.Count != nil {
			line = fmt.Sprintf("%s:%d", f.Path, *f.Count)
		}
		if !out.add(line, fsGrepReserve(walk, path)) {
			more = true
			break
		}
		emitted++
	}
	if shown == 0 && walk.stop != "" {
		out.add("no matches before the scan stopped.", fsGrepReserve(walk, path))
	}
	if shown == 0 && walk.stop == "" {
		out.add("no matches.", 512)
	}
	if more && !result.ScanStopped {
		fmt.Fprintf(&out.b, "[truncated: continue with offset=%d]\n", o.offset+emitted)
	}
	if emitted < shown && result.ScanStopped {
		fmt.Fprintf(&out.b, "[reply truncated: showing %d of %d collected records; use format: \"json\" for collected records; the scan remains partial]\n", emitted, shown)
	}
	if contextCut {
		result.Notes = append(result.Notes, "context cut at the 4096-byte reply budget; use JSON for full context")
	}
	if len(result.Notes) > 0 {
		fmt.Fprintf(&out.b, "[%s]\n", strings.Join(result.Notes, "; "))
	}
	return out.b.String(), nil
}

func fsGrepRelative(root, path string) string {
	rel, _ := filepath.Rel(root, path)
	return filepath.ToSlash(rel)
}
