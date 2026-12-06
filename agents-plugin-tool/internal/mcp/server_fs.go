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
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// server_fs.go is the fs.* read tools a cutover Codex session reads with in
// place of its shell: fs.read, fs.grep and fs.list. They are read-only and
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
	fsGrepScanBytes int64 = 64 << 20
	// fsGrepScanEntries bounds the directory entries fs.grep's walk visits,
	// whatever its glob or the files' sizes let through.
	fsGrepScanEntries = 100000
	// fsGrepFileBytes skips a file larger than this.
	fsGrepFileBytes int64 = 8 << 20
	// fsListScanEntries bounds the directory entries fs.list reads.
	fsListScanEntries = 10000
)

// fsSize names a byte count for a reply.
func fsSize(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d bytes", n)
}

// errFSBinary is fs.read's refusal of a binary file.
var errFSBinary = errors.New("binary file (a NUL byte in its first 8 KiB); fs.read reads text files only")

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
	glob, _ := args["glob"].(string)
	if glob != "" {
		if _, err := filepath.Match(glob, ""); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: bad glob %q: %v", name, glob, err))
		}
	}
	var text string
	switch name {
	case "fs.read":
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
		text, err = fsGrep(grepRoot, path, pattern, glob)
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
	protection := wsdashboard.NewProviderCredentialProtection()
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
	reader := bufio.NewReaderSize(io.TeeReader(bounded, hash), 64<<10)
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

// fsRead returns the text lines of file path after skipping offset lines,
// at most limit of them, each numbered from one.
func fsRead(path string, offset, limit int) (string, error) {
	if offset < 0 {
		return "", errors.New("offset must not be negative")
	}
	if limit <= 0 {
		limit = fsReadDefaultLines
	}
	if limit > fsReadMaxLines {
		limit = fsReadMaxLines
	}
	protection := wsdashboard.NewProviderCredentialProtection()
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
	reader := bufio.NewReaderSize(io.LimitReader(f, fsReadScanBytes), 64<<10)
	head, _ := reader.Peek(fsBinarySniff)
	if fsIsBinary(head) {
		return "", errFSBinary
	}
	var out fsBudget
	lineNo, shown, scanned := 0, 0, int64(0)
	more, cutByBudget := false, false
	for {
		line, err := reader.ReadString('\n')
		if line == "" && err != nil {
			break
		}
		scanned += int64(len(line))
		lineNo++
		if lineNo <= offset {
			continue
		}
		if shown == limit {
			more = true
			break
		}
		text := fsCutLine(strings.TrimRight(line, "\r\n"))
		if !out.add(fmt.Sprintf("%d\t%s", lineNo, text), fsTruncNote) {
			more, cutByBudget = true, true
			break
		}
		shown++
		if err != nil {
			break
		}
	}
	scanCapped := scanned >= fsReadScanBytes && info.Size() > fsReadScanBytes
	switch {
	case shown == 0 && lineNo <= offset && !scanCapped:
		return fmt.Sprintf("(no lines after offset %d; the file has %d lines)\n", offset, lineNo), nil
	case cutByBudget:
		fmt.Fprintf(&out.b, "[truncated at the %d-byte reply budget after line %d; continue with offset=%d]\n", fsResultBudget, offset+shown, offset+shown)
	case more:
		fmt.Fprintf(&out.b, "[more lines follow line %d; continue with offset=%d]\n", offset+shown, offset+shown)
	case scanCapped:
		fmt.Fprintf(&out.b, "[stopped after reading %s of the file; lines beyond it are not reachable with fs.read]\n", fsSize(fsReadScanBytes))
	}
	return out.b.String(), nil
}

// fsGlobMatch reports whether name passes glob; an empty glob passes all.
func fsGlobMatch(glob, name string) bool {
	if glob == "" {
		return true
	}
	ok, _ := filepath.Match(glob, name)
	return ok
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
func fsGrep(root, path, pattern, glob string) (string, error) {
	if pattern == "" {
		return "", errors.New("pattern is required")
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("bad pattern: %v", err)
	}
	protection := wsdashboard.NewProviderCredentialProtection()
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	var out fsBudget
	matches, files, skippedBinary, skippedLarge := 0, 0, 0, 0
	scanned := int64(0)
	stop := ""
	searchFile := func(file string, size int64) error {
		if size > fsGrepFileBytes {
			skippedLarge++
			return nil
		}
		if files == fsGrepMaxFiles {
			stop = fmt.Sprintf("stopped after %d files", fsGrepMaxFiles)
			return fs.SkipAll
		}
		if scanned >= fsGrepScanBytes {
			stop = fmt.Sprintf("stopped after reading %s", fsSize(fsGrepScanBytes))
			return fs.SkipAll
		}
		f, err := os.Open(file)
		if err != nil {
			return nil
		}
		defer f.Close()
		if _, err := fsCheckOpened(f, protection); err != nil {
			if file == path {
				return err
			}
			return nil
		}
		files++
		// The bytes actually read count, not the size stat saw nor what
		// the search consumed: a file that grows while it is read stops at
		// what is left, and the reader's read-ahead (a binary file's sniff
		// reads a whole buffer) is charged as read.
		budget := fsGrepScanBytes - scanned
		limited := &io.LimitedReader{R: f, N: budget}
		defer func() { scanned += budget - limited.N }()
		reader := bufio.NewReaderSize(limited, 64<<10)
		head, _ := reader.Peek(fsBinarySniff)
		if fsIsBinary(head) {
			skippedBinary++
			return nil
		}
		name := fsDisplayPath(root, file)
		lineNo := 0
		for {
			line, err := reader.ReadString('\n')
			if err != nil && limited.N == 0 && fsMoreToRead(f) {
				// Cut at the scan budget: a partial last line is not
				// searched.
				stop = fmt.Sprintf("stopped after reading %s", fsSize(fsGrepScanBytes))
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
				if !out.add(fmt.Sprintf("%s:%d:%s", name, lineNo, fsCutLine(text)), fsTruncNote) {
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
			if !d.Type().IsRegular() || !fsGlobMatch(glob, d.Name()) {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			return searchFile(p, fi.Size())
		}, func() {
			stop = fmt.Sprintf("stopped after visiting %d directory entries; narrow the path or glob", fsGrepScanEntries)
		})
		if walkErr != nil && !errors.Is(walkErr, fs.SkipAll) {
			return "", walkErr
		}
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
func fsWalk(root string, protection *wsdashboard.ProviderCredentialProtection, visit func(path string, d fs.DirEntry) error, capped func()) error {
	queue := []string{root}
	visited := 0
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		f, err := os.Open(dir)
		if err != nil {
			if dir == root {
				return err
			}
			continue
		}
		if _, err := fsCheckOpened(f, protection); err != nil {
			f.Close()
			if dir == root {
				return err
			}
			continue
		}
		for {
			entries, err := f.ReadDir(min(fsWalkBatch, fsGrepScanEntries-visited+1))
			sort.Slice(entries, func(a, b int) bool { return entries[a].Name() < entries[b].Name() })
			for _, e := range entries {
				if visited++; visited > fsGrepScanEntries {
					f.Close()
					capped()
					return fs.SkipAll
				}
				p := filepath.Join(dir, e.Name())
				if protection.DeniesName(p) {
					continue
				}
				if e.IsDir() {
					if e.Name() != ".git" {
						queue = append(queue, p)
					}
					continue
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
	protection := wsdashboard.NewProviderCredentialProtection()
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
		if !fsGlobMatch(glob, e.Name()) || protection.DeniesName(filepath.Join(path, e.Name())) {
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
// supplies Lstat metadata, so a symlink's size describes the link itself.
func fsListJSON(path, glob string) (string, error) {
	protection := wsdashboard.NewProviderCredentialProtection()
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
		if !fsGlobMatch(glob, e.Name()) || protection.DeniesName(filepath.Join(path, e.Name())) {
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
		}
		result.Entries = append(result.Entries, item)
	}
	sort.Slice(result.Entries, func(i, j int) bool { return result.Entries[i].Name < result.Entries[j].Name })
	encoded, err := json.Marshal(result)
	return string(encoded), err
}
