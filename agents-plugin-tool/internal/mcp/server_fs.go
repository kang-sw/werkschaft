package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsbufio"
	"github.com/kang-sw/devenv/internal/wsdo"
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

// callFS runs the admitted fs.* read tools for a bound session. A ws/do
// CallBudget on ctx lifts the text reply caps (fsLimits).
func (s *Server) callFS(ctx context.Context, id json.RawMessage, name string, args, meta map[string]any, opts dispatchOptions) (resp response) {
	doCall := opts.doCall
	lim := fsLimitsFrom(ctx)
	raw, _ := args["path"].(string)
	if (name == "fs.glob" || name == "code.symbols") && raw == "" {
		raw = "."
	}
	var reach *fsReadReach
	if name == "fs.read" || name == "fs.grep" || name == "fs.list" || name == "fs.glob" {
		var direct fsReadDiagnostics
		diagnostics := &direct
		if doCall != nil {
			diagnostics = &doCall.fsReadDiagnostics
		} else {
			defer func() { resp = direct.appendTo(resp, fsResultBudget) }()
		}
		var err error
		reach, err = s.admitFSRead(raw, diagnostics)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
	}
	var root string
	var entry sessionEntry
	var err error
	if hosted, ok := s.hostedSessionEntry(); ok && hosted.companionRole == CompanionRoleRigStudio {
		// The connection binding alone names a Rig Studio pack root.
		root, entry = hosted.root, hosted
	} else if reach != nil {
		root = reach.root
		// Only the bound key can supply ancillary handler context.
		entry, _ = s.lookupSession(reach.key)
	} else {
		root, entry, err = s.resolveToolRootEntry(args, meta)
	}
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if strings.TrimSpace(raw) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: path is required", name))
	}
	path := fsResolvePath(root, raw)
	if reach != nil {
		// Preserve raw link/.. components until the protection checks and the
		// kernel have both interpreted them, instead of cleaning an escape away.
		path = raw
		if !filepath.IsAbs(path) {
			path = root + string(filepath.Separator) + raw
		}
		reach.requested = path
	}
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
	key, _ := args["session_key"].(string)
	if entry.companionRole == CompanionRoleRigStudio {
		key = s.hostedSessionKey()
	}
	if reach != nil {
		key = reach.key
	}
	guard := s.newFSCacheGuard(key)
	guard.reach = reach
	if reach != nil {
		reach.guard = guard
	}
	if name == "fs.read" && s.routerExplore {
		// Exact-file reads only: never a listing, walk or grep.
		guard.exploreLead = func() string { return s.routerExploreAttachmentLead(key) }
	}
	glob, _ := args["glob"].(string)
	if glob != "" {
		compile := func(g string) error {
			if name == "fs.grep" || name == "code.symbols" {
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
		// Static preflight grants no runtime authority. Dispatch proves the
		// actual path again, and a path-exempt call rechecks immediately before
		// the ordinary protected reader runs. Baseline/unlocked reads do no
		// extra filesystem work here.
		if opts.prepareReadExempt != nil && *opts.prepareReadExempt &&
			(path != raw || !s.prepareSpillReadPath(raw)) {
			resp := toolErrorTextResponse(id, "prepare_locked: "+s.prepareSpillReadAdvice())
			resp.prepareRefusal = true
			return resp
		}
		if image, handled := s.readFSImage(id, path, args, guard); handled {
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
			if _, explicit := args["max_bytes"]; lim.inDo && !explicit {
				// Only an explicit max_bytes authorizes a truncated slice in ws/do.
				values[3] = 0
			}
			if err == nil {
				text, err = fsReadJSON(lim, guard, path, values[0], values[1], values[2], values[3])
			}
		} else if _, hasByteOffset := args["byte_offset"]; hasByteOffset {
			err = errors.New(`byte_offset and max_bytes require format: "json"`)
		} else if _, hasMaxBytes := args["max_bytes"]; hasMaxBytes {
			err = errors.New(`byte_offset and max_bytes require format: "json"`)
		} else {
			defaultLines := fsReadDefaultLines
			if lim.inDo {
				defaultLines = 0 // the whole file
			}
			text, err = fsRead(lim, guard, path, intFromArgument(args["offset"], 0), intFromArgument(args["limit"], defaultLines))
		}
	case "code.symbols":
		text, err = s.codeSymbols(ctx, entry, grepRoot, path, guard, lim, args)
	case "fs.grep":
		if err = fsGrepRetiredSymbolArgs(args); err != nil {
			break
		}
		pattern, _ := args["pattern"].(string)
		advanced := false
		for _, key := range []string{"mode", "before", "after", "context_lines", "case_insensitive", "literal", "respect_gitignore", "offset", "limit", "format"} {
			if _, ok := args[key]; ok {
				advanced = true
				break
			}
		}
		if !advanced {
			text, err = fsGrep(grepRoot, path, pattern, glob, fsGrepOptions{guard: guard, allowGitSearch: s.toolAllowed(gitSearchTool), limits: lim})
			break
		}
		o := fsGrepOptions{guard: guard, limits: lim}
		o.mode, _ = args["mode"].(string)
		o.insensitive, _ = args["case_insensitive"].(bool)
		o.literal, _ = args["literal"].(bool)
		o.respectIgnore = true
		if value, ok := args["respect_gitignore"].(bool); ok {
			o.respectIgnore = value
		}
		o.jsonFormat = args["format"] == "json"
		// rg -C convention: context_lines (clamped 0..20) is the default for
		// both sides; an explicitly supplied before/after key, including 0,
		// overrides only its own side.
		contextLines, ctxErr := exactIntegerArgument(args, "context_lines", 0)
		if ctxErr != nil {
			err = ctxErr
			break
		}
		contextLines = max(0, min(contextLines, 20))
		values := []int{contextLines, contextLines, 0, fsGrepMaxMatches}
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
				text, err = fsGlob(lim, guard, path, pattern, respectIgnore, offset, limit, args["format"] == "json", s.toolAllowed(gitSearchTool))
			}
		}
	case "fs.list":
		if format, _ := args["format"].(string); format == "json" {
			text, err = fsListJSON(lim, guard, path, glob)
		} else {
			text, err = fsList(lim, guard, path, glob)
		}
	default:
		err = fmt.Errorf("unknown fs tool %s", name)
	}
	if errors.Is(err, wsdo.ErrPayloadCeiling) {
		// CallBudget.Exceeded already names the tool.
		return toolTextResponse(id, "", err)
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

// fsLimits is one fs.* call's reply bounds. The zero value is a direct MCP
// call: fsResultBudget text replies, fsLineBytes line cuts and the fs.read
// line and fs.list entry caps. A ws/do inner call (inDo) returns into the
// script heap instead of the model context, so those caps lift to the
// CallBudget ceiling and a reply over it fails closed rather than being cut.
// Scan caps and count defaults that already report continuation stay.
type fsLimits struct {
	inDo   bool
	budget wsdo.CallBudget
}

// fsLimitsFrom reads the ws/do CallBudget carried by ctx.
func fsLimitsFrom(ctx context.Context) fsLimits {
	b, ok := wsdo.CallBudgetFrom(ctx)
	return fsLimits{inDo: ok, budget: b}
}

// cut is fsCutLine for a direct reply and line itself inside ws/do.
func (l fsLimits) cut(line string) string {
	if l.inDo {
		return line
	}
	return fsCutLine(line)
}

// reply is an empty text reply bounded by fsResultBudget, or inside ws/do
// by the CallBudget ceiling.
func (l fsLimits) reply() fsBudget {
	if l.inDo {
		return fsBudget{ceiling: l.budget.Max()}
	}
	return fsBudget{}
}

// fit fails a finished ws/do reply over the ceiling closed; a direct reply
// passes through.
func (l fsLimits) fit(tool, text, narrowing string) (string, error) {
	if l.inDo && !l.budget.Fits(len(text)) {
		return "", l.budget.Exceeded(tool, len(text), narrowing)
	}
	return text, nil
}

// fsBudget collects one reply's text up to fsResultBudget bytes, or up to
// ceiling when that is set (inside ws/do).
type fsBudget struct {
	b    strings.Builder
	full bool
	// ceiling, when positive, replaces fsResultBudget and every reserve: a
	// line past it sets full and the reply fails closed instead of being cut.
	ceiling int
}

// add appends line and a newline when it fits, and reports whether it did;
// once a line does not fit, nothing more is added.
func (f *fsBudget) add(line string, reserve int) bool {
	if f.ceiling > 0 {
		reserve = fsResultBudget - f.ceiling
	}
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

// fsReadJSONNarrowing names fs.read's JSON chunking arguments for a ws/do
// fail-closed reply.
const fsReadJSONNarrowing = `offset/byte_offset/limit for a smaller window, or max_bytes for a truncated slice`

// fsReadJSON hashes and counts the whole file in one streaming pass. Even an
// oversized line retains only maxBytes+1 candidate bytes, not the whole line.
// Inside ws/do maxBytes clamps to the CallBudget ceiling, and a non-positive
// maxBytes asks for the window losslessly: a window over the ceiling fails
// closed, sized by the same pass.
func fsReadJSON(lim fsLimits, guard *fsCacheGuard, path string, offset, byteOffset, limit, maxBytes int) (string, error) {
	if offset < 0 {
		return "", errors.New("offset must not be negative")
	}
	if byteOffset < 0 {
		return "", errors.New("byte_offset must not be negative")
	}
	lossless := false
	if lim.inDo {
		lossless = maxBytes <= 0
		maxBytes = lim.budget.Clamp(maxBytes)
	} else {
		maxBytes = max(1, min(maxBytes, 262144))
	}
	protection := newFSProtection(guard)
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
	// windowBytes sizes the requested window for a lossless overflow.
	windowBytes, overflow := 0, false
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
			if lossless && line >= offset && (limit <= 0 || line-offset < limit) {
				windowBytes += lineBytes - start
			}
			if line >= offset && !result.Truncated {
				segmentBytes := lineBytes - start
				switch {
				case limit > 0 && result.LinesReturned >= limit:
					stop(line, nil)
				case segmentBytes > maxBytes-out.Len():
					if lossless {
						// Stop collecting; the pass goes on to size the window.
						overflow, result.Truncated = true, true
						break
					}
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
	if overflow {
		return "", lim.budget.Exceeded("fs.read", windowBytes, fsReadJSONNarrowing)
	}
	result.Content = out.String()
	if !utf8.ValidString(result.Content) {
		return "", errors.New("chunk is not valid UTF-8; JSON read requires lossless UTF-8 content")
	}
	result.SHA256 = fmt.Sprintf("%x", hash.Sum(nil))
	encoded, err := json.Marshal(result)
	return string(encoded), err
}
