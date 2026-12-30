package mcp

import (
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
	"time"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/regexcache"
	"github.com/kang-sw/devenv/internal/wsbufio"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

func fsCheckOpened(file *os.File, protection interface {
	CheckOpened(*os.File, os.FileInfo) error
}) (os.FileInfo, error) {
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
func fsWalk(root string, protection *fsProtection, visit func(path string, d fs.DirEntry) error, capped func(), options ...*fsWalkOptions) error {
	o := &fsWalkOptions{protection: protection}
	if len(options) > 0 {
		o = options[0]
	}
	type directory struct {
		path  string
		depth int
		rules []fsIgnoreRule
	}
	if fsWalkReach(protection) != nil {
		if err := protection.CheckPath(root); err != nil {
			return err
		}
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
		if fsWalkReach(protection) != nil {
			if err := protection.CheckPath(dir); err != nil {
				if dir == root || errors.Is(err, wsdashboard.ErrProviderCredentialScanBudget) {
					return err
				}
				continue
			}
			if dir != root {
				info, err := os.Lstat(dir)
				if err != nil || !info.IsDir() {
					continue // a queued directory may have become a symlink
				}
			}
		}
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
		// Ignore-file opens replace the protection's remembered handle.
		openedDir := protection.OpenedPath(f)
		rules := current.rules
		if o.respectIgnore {
			ignorePath := fsWalkEntryPath(protection, dir, ".gitignore")
			var local []fsIgnoreRule
			if fsWalkReach(protection) != nil && openedDir != "" {
				local = o.readIgnoreRules(ignorePath, openedDir)
			} else {
				local = o.readIgnore(ignorePath)
			}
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
				p := fsWalkEntryPath(protection, dir, e.Name())
				// Stop diagnostics may name only admitted entries, including links.
				if protection.DeniesEntry(dir, openedDir, e.Name()) ||
					(e.Type()&fs.ModeSymlink != 0 && protection.DeniesLink(p)) {
					continue
				}
				if o.checkTime(p) {
					f.Close()
					return stop()
				}
				o.entries++
				if o.entries > fsGrepScanEntries {
					f.Close()
					o.halt("entries", fsWalkEntryPath(protection, dir, e.Name()))
					return stop()
				}
				if e.Name() == ".git" && (e.IsDir() || o.directories) {
					continue
				}
				ignorePath := p
				if fsWalkReach(protection) != nil && openedDir != "" {
					// Match physical scopes without resolving ordinary entries again.
					ignorePath = filepath.Join(openedDir, e.Name())
				}
				if o.respectIgnore && fsIgnored(rules, ignorePath, e.IsDir()) {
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

// fsListNarrowing names fs.list's narrowing argument for a ws/do
// fail-closed reply.
const fsListNarrowing = "glob"

// fsList lists directory path's entries whose name passes glob, sorted,
// with a trailing slash on directories. Inside ws/do every scanned entry is
// listed and a reply over the CallBudget ceiling fails closed.
func fsList(lim fsLimits, guard *fsCacheGuard, path, glob string) (string, error) {
	matcher, globErr := compileFSBasenameMatcher(glob)
	if globErr != nil {
		return "", globErr
	}

	protection := newFSProtection(guard)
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
	openedDir := protection.OpenedPath(dir)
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
		if !matcher.MatchString(e.Name()) || protection.DeniesEntry(path, openedDir, e.Name()) ||
			(e.Type()&fs.ModeSymlink != 0 && protection.DeniesLink(fsWalkEntryPath(protection, path, e.Name()))) {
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
	out := lim.reply()
	shown := 0
	for _, name := range names {
		if !lim.inDo && shown == fsListMaxEntries {
			break
		}
		if !out.add(name, fsTruncNote) {
			if lim.inDo {
				return "", lim.budget.Exceeded("fs.list", -1, fsListNarrowing)
			}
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
	return lim.fit("fs.list", out.b.String(), fsListNarrowing)
}

// fsListJSON uses the text listing's filters and scan cap. DirEntry.Info
// supplies Lstat metadata, so a symlink's size and mtime describe the link itself.
func fsListJSON(lim fsLimits, guard *fsCacheGuard, path, glob string) (string, error) {
	matcher, globErr := compileFSBasenameMatcher(glob)
	if globErr != nil {
		return "", globErr
	}

	protection := newFSProtection(guard)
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
	openedDir := protection.OpenedPath(dir)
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
		if !matcher.MatchString(e.Name()) || protection.DeniesEntry(path, openedDir, e.Name()) ||
			(e.Type()&fs.ModeSymlink != 0 && protection.DeniesLink(fsWalkEntryPath(protection, path, e.Name()))) {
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
	if err != nil {
		return "", err
	}
	return lim.fit("fs.list", string(encoded), fsListNarrowing)
}

type fsGlobEntry struct {
	Path      string `json:"path"`
	IsDir     bool   `json:"is_dir"`
	IsSymlink bool   `json:"is_symlink"`
	Size      *int64 `json:"size,omitempty"`
	Mtime     string `json:"mtime,omitempty"`
}

// fsGlobNarrowing names fs.glob's narrowing arguments for a ws/do
// fail-closed reply.
const fsGlobNarrowing = "limit/offset, a narrower path or pattern"

// fsGlob pages the entries beneath directory path that match pattern.
// Inside ws/do the text page is not byte-bounded and a page over the
// CallBudget ceiling fails closed.
func fsGlob(lim fsLimits, guard *fsCacheGuard, path, pattern string, respectIgnore bool, offset, limit int, jsonFormat bool, allowGitSearch ...bool) (string, error) {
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
	protection := newFSProtection(guard)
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
		if err := protection.CheckEntry(p, d); err != nil {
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
		if err != nil {
			return "", err
		}
		return lim.fit("fs.glob", string(data), fsGlobNarrowing)
	}
	out := lim.reply()
	shown := 0
	for _, e := range result.Entries {
		name := e.Path
		if e.IsDir {
			name += "/"
		}
		if !out.add(name, 256) {
			if lim.inDo {
				return "", lim.budget.Exceeded("fs.glob", -1, fsGlobNarrowing)
			}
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
	return lim.fit("fs.glob", out.b.String(), fsGlobNarrowing)
}

// fsGrepNarrowing names fs.grep's narrowing arguments for a ws/do
// fail-closed reply.
const fsGrepNarrowing = `limit/offset, a narrower path or glob, or mode: "files" / "count"`

type fsGrepOptions struct {
	allowGitSearch                                  bool
	limits                                          fsLimits
	guard                                           *fsCacheGuard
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
	re, err := regexcache.Compile(pattern)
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
	protection := newFSProtection(o.guard)
	if err := protection.CheckPath(path); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	walk := &fsWalkOptions{respectIgnore: o.respectIgnore, protection: protection, pruneDir: matcher.pruneDir}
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
	// Inside ws/do collected bytes stop the search once past the ceiling, so
	// an overflowing page fails closed without holding the whole scan.
	collected, overflow := 0, false
	charge := func(text string) {
		if o.limits.inDo {
			collected += len(text)
			overflow = overflow || !o.limits.budget.Fits(collected)
		}
	}
	cut := func(text string) string {
		if o.limits.inDo {
			return text
		}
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
					charge(clipped)
				}
				if hit {
					if records >= o.offset {
						if len(matches) < o.limit {
							m := fsGrepMatch{Path: name, Line: lineNo, Text: clipped}
							m.Before = append([]fsGrepLine(nil), history...)
							matches = append(matches, m)
							charge(clipped)
							for _, l := range history {
								charge(l.Text)
							}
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
				if overflow || (more && (len(matches) == 0 || lineNo-matches[len(matches)-1].Line >= o.after)) {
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
		if more || overflow || walk.stop != "" {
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
	if overflow {
		return "", o.limits.budget.Exceeded("fs.grep", -1, fsGrepNarrowing)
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
		if err != nil {
			return "", err
		}
		return o.limits.fit("fs.grep", string(data), fsGrepNarrowing)
	}
	out := o.limits.reply()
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
		if emitted == 0 && !o.limits.inDo {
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
			if o.limits.inDo {
				return "", o.limits.budget.Exceeded("fs.grep", -1, fsGrepNarrowing)
			}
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
			if o.limits.inDo {
				return "", o.limits.budget.Exceeded("fs.grep", -1, fsGrepNarrowing)
			}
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
	return o.limits.fit("fs.grep", out.b.String(), fsGrepNarrowing)
}

func fsGrepRelative(root, path string) string {
	rel, _ := filepath.Rel(root, path)
	return filepath.ToSlash(rel)
}
