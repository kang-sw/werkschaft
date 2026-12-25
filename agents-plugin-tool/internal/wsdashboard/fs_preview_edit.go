package wsdashboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// Preview edits replace type-5 files that other tools read directly. Source is
// loaded lazily; unchanged saves never create a temporary file.
type fsPreviewEditRequest struct {
	Path           string `json:"path"`
	Root           string `json:"root"`
	Content        string `json:"content"`
	ExpectedSHA256 string `json:"expected_sha256"`
	Force          bool   `json:"force"`
}

func previewEditError(w http.ResponseWriter, status int, message, reason string) {
	writeJSON(w, status, struct {
		Error          string `json:"error"`
		Editable       bool   `json:"editable"`
		ReadonlyReason string `json:"readonly_reason,omitempty"`
	}{message, false, reason})
}

func cleanPreviewPath(path string) (string, bool) {
	if path == "" || len(path) > openTargetMax || !utf8.ValidString(path) ||
		strings.ContainsRune(path, 0) || strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, "\\") || filepath.VolumeName(path) != "" ||
		strings.Contains(path, ":") {
		return "", false
	}
	// Both separators are syntax on every host, including a Windows path
	// submitted to a Unix daemon.
	path = strings.ReplaceAll(path, "\\", "/")
	for _, part := range strings.Split(path, "/") {
		if part == ".." {
			return "", false
		}
	}
	path = filepath.Clean(filepath.FromSlash(path))
	return path, path != "."
}

func previewEditKind(rel string) string {
	if framedFile(rel) {
		return "unsupported"
	}
	if _, ok := imageType(rel); ok {
		return "image"
	}
	if _, ok := videoType(rel); ok {
		return "video"
	}
	if _, ok := audioType(rel); ok {
		return "audio"
	}
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".md", ".markdown":
		return "markdown"
	case ".diff", ".patch":
		return "diff"
	case ".pdf":
		return "pdf"
	}
	return "text"
}

// previewEditPolicy orders inexpensive refusals before resolving write roots
// or constructing the startup guard. Preview callers reuse their existing
// stat and binary verdict; no file content is read here.
func previewEditPolicy(r *http.Request, deny *denySet, root, rel, kind string, source bool, info os.FileInfo, binary bool) (string, string) {
	return previewEditPolicyWithReal(r, deny, root, rel, "", kind, source, info, binary, nil)
}

func previewEditMetadataPolicy(r *http.Request, deny *denySet, root, rel, real, kind string, source bool, info os.FileInfo, binary bool, contained func() bool) (string, string) {
	return previewEditPolicyWithReal(r, deny, root, rel, real, kind, source, info, binary, contained)
}

func previewEditPolicyWithReal(r *http.Request, deny *denySet, root, rel, real, kind string, source bool, info os.FileInfo, binary bool, contained func() bool) (string, string) {
	if !localViewer(r) {
		return "", "remote_viewer"
	}
	if native, ok := relativeInside(root, rel); !ok || !insideRel(native) {
		return "", "outside_file"
	}
	if source || framedFile(rel) {
		return "", "unsupported_kind"
	}
	if k := previewEditKind(rel); k != "text" && k != "markdown" {
		return "", "unsupported_kind"
	}
	if kind != "text" && kind != "markdown" && kind != "none" {
		return "", "unsupported_kind"
	}
	if info != nil && info.Size() > fileViewMax {
		return "", "too_large"
	}
	if binary {
		return "", "binary"
	}
	if kind == "none" {
		return "", "unsupported_kind"
	}
	if _, ok := cleanPreviewPath(rel); !ok {
		return "", "outside_file"
	}
	if gitSegment(rel) || gitSegment(root) {
		return "", "git_path"
	}
	if info != nil && info.Mode()&os.ModeSymlink != 0 {
		return "", "symlink_escape"
	}
	if info != nil && !info.Mode().IsRegular() {
		return "", "unsupported_kind"
	}
	if info != nil && info.Mode().Perm()&0o222 == 0 {
		return "", "readonly_fs"
	}
	if real != "" {
		full := filepath.Join(root, rel)
		if gitSegment(full) || gitSegment(real) {
			return "", "git_path"
		}
		// Local viewing permits outside and final-symlink reads. Editing does
		// not, so retain these checks even though the handle is securely open.
		if !contained() {
			return "", "symlink_escape"
		}
		entry, err := os.Lstat(full)
		if err != nil || entry.Mode()&os.ModeSymlink != 0 {
			return "", "symlink_escape"
		}
		for _, p := range []string{full, real} {
			if _, status := attachmentAccess(p); status != 0 {
				return "", "attachment"
			}
		}
		// The secure opener already checked denied identities, including hardlinks
		// and directory aliases. Reuse its request-local deny set.
		if deny.denied(full) || deny.denied(real) {
			return "", "sensitive_path"
		}
		guard := previewPersistGuard(deny.guardHomes(), root, filepath.Dir(real))
		if guard.blocks(full, false) || guard.blocks(real, false) {
			return "", "startup_guard"
		}
		return real, ""
	}
	return previewEditLocation(deny, root, rel)
}

// previewEditLocation resolves even a missing tail one component at a time.
// This prevents a deleted target from concealing a symlinked ancestor escape.
// A final symlink is always refused, as openContainedVia requires.
func previewEditLocation(deny *denySet, root, rel string) (string, string) {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "symlink_escape"
	}
	roots := []string{filepath.Clean(root)}
	if realRoot != roots[0] {
		roots = append(roots, realRoot)
	}
	full := filepath.Join(root, rel)
	real := realRoot
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts {
		real = filepath.Join(real, part)
		info, err := os.Lstat(real)
		if errors.Is(err, fs.ErrNotExist) {
			for _, rest := range parts[i+1:] {
				real = filepath.Join(real, rest)
			}
			break
		}
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return "", "readonly_fs"
			}
			return "", "symlink_escape"
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if i == len(parts)-1 {
				return "", "symlink_escape"
			}
			real, err = filepath.EvalSymlinks(real)
			if err != nil {
				return "", "symlink_escape"
			}
		}
		if gitSegment(real) {
			return "", "git_path"
		}
		if p, err := filepath.Rel(realRoot, real); err != nil || (p != "." && !insideRel(p)) {
			return "", "symlink_escape"
		}
	}
	if gitSegment(full) || gitSegment(real) {
		return "", "git_path"
	}
	// Classify attachment storage before the blanket dashboard denylist,
	// including deleted attachment blobs and aliases of their parent.
	for _, p := range []string{full, real} {
		if _, status := attachmentAccess(p); status != 0 {
			return "", "attachment"
		}
	}
	deny.aliasRoots(append(roots, filepath.Dir(real)))
	if deny.denied(full) || deny.denied(real) {
		return "", "sensitive_path"
	}
	guard := newPersistGuard(deny.guardHomes(), append(roots, filepath.Dir(real))...)
	if guard.blocks(full, false) || guard.blocks(real, false) {
		return "", "startup_guard"
	}
	return real, ""
}

// fsWritePreview is deliberately separate from fsWriteSession: host0 gains
// only the explicit-root preview save/draft authority.
func (d *Daemon) fsWritePreview(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		previewEditError(w, 405, "method not allowed", "")
		return false
	}
	local, own := TrustedWrite(r)
	if !local {
		previewEditError(w, 403, "local browser required", "remote_viewer")
		return false
	}
	if !own || !localBrowseViewer(r) || crossSiteFetch(r) {
		previewEditError(w, 403, "cross-origin request refused", "")
		return false
	}
	return true
}

func (d *Daemon) previewEditRoot(w http.ResponseWriter, viewer fileViewerPolicy, replyID, raw string, resolve bool) (root string, session, ok bool) {
	project := ""
	if replyID != LocalBrowseAnchor {
		if d.index == nil || !ValidReplyID(replyID) {
			fsNotFound(w)
			return
		}
		s, found := d.index.Session(replyID)
		if !found || s.Project == "" {
			fsNotFound(w)
			return
		}
		project = s.Project
	} else if raw == "" {
		previewEditError(w, 400, "an explicit root is required", "")
		return
	}
	root = project
	if raw != "" {
		var problem *rootProblem
		root, problem = validateBrowseRoot(viewer.newDenySet(), raw)
		if problem != nil {
			reason := ""
			if problem.code == "root_protected" {
				reason = "sensitive_path"
			}
			previewEditError(w, problem.status, problem.message, reason)
			return "", false, false
		}
	}
	// Match preview's session-root link rules, without opening the draft file.
	session = project != "" && root == filepath.Clean(project)
	if !resolve {
		return root, session, true
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		fsNotFound(w)
		return "", false, false
	}
	return resolved, session, true
}

func decodePreviewEdit(w http.ResponseWriter, r *http.Request, req *fsPreviewEditRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var big *http.MaxBytesError
		status := 400
		if errors.As(err, &big) {
			status = 413
		}
		previewEditError(w, status, "request body is too large or unreadable", "")
		return false
	}
	// encoding/json otherwise replaces invalid UTF-8 with U+FFFD.
	if !utf8.Valid(raw) {
		previewEditError(w, 400, "content must be UTF-8 without NUL bytes", "binary")
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		previewEditError(w, 400, "malformed request", "")
		return false
	}
	if err = dec.Decode(req); err == nil {
		var extra any
		err = dec.Decode(&extra)
		if err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("trailing value")
		}
	}
	if err != nil {
		previewEditError(w, 400, "malformed request", "")
		return false
	}
	if !utf8.ValidString(req.Content) || strings.ContainsRune(req.Content, 0) {
		previewEditError(w, 400, "content must be UTF-8 without NUL bytes", "binary")
		return false
	}
	return true
}

func previewPolicyError(w http.ResponseWriter, reason string) {
	status := 403
	if reason == "too_large" {
		status = 413
	}
	message := "file is not editable"
	if reason == "readonly_fs" {
		message = "file is read-only"
	}
	previewEditError(w, status, message, reason)
}

func previewSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func previewEOL(data []byte) (eol string, bom, dominantCRLF bool) {
	bom = bytes.HasPrefix(data, []byte("\xef\xbb\xbf"))
	crlf := bytes.Count(data, []byte("\r\n"))
	lf := bytes.Count(data, []byte("\n")) - crlf
	eol = "lf"
	if crlf > 0 {
		eol = "crlf"
		if lf > 0 {
			eol = "mixed"
		}
	}
	return eol, bom, crlf > lf
}

func previewRawText(data []byte) string {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

func (d *Daemon) handleFSSource(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodGet {
		previewEditError(w, 405, "method not allowed", "")
		return
	}
	if !localBrowseViewer(r) {
		reason := ""
		if !localViewer(r) {
			reason = "remote_viewer"
		}
		previewEditError(w, 403, "local same-origin browser required", reason)
		return
	}
	rel, valid := cleanPreviewPath(r.URL.Query().Get("path"))
	if !valid {
		previewEditError(w, 400, "invalid relative path", "")
		return
	}
	viewer := d.fileViewer(r)
	root, _, ok := d.previewEditRoot(w, viewer, replyID, r.URL.Query().Get("root"), true)
	if !ok {
		return
	}
	f, info, _, ok := openPreviewEdit(w, r, viewer, root, rel)
	if !ok {
		return
	}
	if f == nil {
		fsNotFound(w)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fileViewMax+1))
	if err != nil {
		previewIOError(w, err)
		return
	}
	if len(data) > fileViewMax {
		previewPolicyError(w, "too_large")
		return
	}
	if !viewableText(data) {
		previewPolicyError(w, "binary")
		return
	}
	eol, bom, _ := previewEOL(data)
	writeJSON(w, 200, struct {
		Path     string `json:"path"`
		Root     string `json:"root"`
		Kind     string `json:"kind"`
		RawText  string `json:"raw_text"`
		SHA256   string `json:"sha256"`
		MtimeNS  int64  `json:"mtime_ns"`
		Size     int64  `json:"size"`
		EOL      string `json:"eol"`
		HasBOM   bool   `json:"has_bom"`
		Editable bool   `json:"editable"`
	}{filepath.ToSlash(rel), filepath.ToSlash(root), previewEditKind(rel), previewRawText(data),
		previewSHA(data), info.ModTime().UnixNano(), info.Size(), eol, bom, true})
}

// openPreviewEdit keeps authorization between openContainedVia's identity
// checks. A missing file returns nil with ok=true for save's conflict path.
// Each check builds a fresh set under the viewer's policy.
func openPreviewEdit(w http.ResponseWriter, r *http.Request, viewer fileViewerPolicy, root, rel string) (*os.File, os.FileInfo, string, bool) {
	deny := viewer.newDenySet()
	info, err := os.Lstat(filepath.Join(root, rel))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		if _, reason := previewEditLocation(deny, root, rel); reason != "" {
			previewPolicyError(w, reason)
		} else {
			previewIOError(w, err)
		}
		return nil, nil, "", false
	}
	real, reason := previewEditPolicy(r, deny, root, rel, previewEditKind(rel), false, info, false)
	if reason != "" {
		previewPolicyError(w, reason)
		return nil, nil, "", false
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, real, true
	}
	var refused string
	f, _, info, ok := openContainedVia(root, rel, func(full, resolved string) bool {
		_, refused = previewEditLocation(viewer.newDenySet(), root, rel)
		return refused == "" && sameLocalSpelling(real, resolved)
	}, func(info os.FileInfo) bool {
		if deny.opened(info) {
			refused = "sensitive_path"
			return true
		}
		return false
	})
	if !ok {
		if refused == "" {
			refused = "symlink_escape"
		}
		previewPolicyError(w, refused)
		return nil, nil, "", false
	}
	return f, info, real, true
}

func previewIOError(w http.ResponseWriter, err error) {
	if errors.Is(err, fs.ErrPermission) {
		previewPolicyError(w, "readonly_fs")
		return
	}
	status := 500
	if errors.Is(err, fs.ErrNotExist) {
		status = 404
	}
	previewEditError(w, status, writeCause(err).Error(), "")
}

func previewConflict(w http.ResponseWriter, info os.FileInfo, data []byte) {
	a := map[string]any{"error": "conflict", "sha256": "", "mtime_ns": int64(0), "size": int64(0)}
	if info == nil {
		a["missing"] = true
	} else {
		a["sha256"], a["mtime_ns"], a["size"] = previewSHA(data), info.ModTime().UnixNano(), info.Size()
	}
	writeJSON(w, 409, a)
}

type fsPreviewSaveAnswer struct {
	Saved            bool         `json:"saved"`
	Noop             bool         `json:"noop"`
	SHA256           string       `json:"sha256"`
	MtimeNS          int64        `json:"mtime_ns"`
	Size             int64        `json:"size"`
	EOL              string       `json:"eol"`
	HasBOM           bool         `json:"has_bom"`
	RenderedHTML     string       `json:"rendered_html,omitempty"`
	HighlightedLines [][]GitPiece `json:"highlighted_lines,omitempty"`
}

func previewEditTargets(root, replyID, rel string, session bool) wswhiteboard.TextTargets {
	if session {
		return fileViewTargets(root, replyID, filepath.Dir(rel))
	}
	return wswhiteboard.TextTargets{}
}

func previewSaveAnswer(w http.ResponseWriter, root, replyID, rel string, session, saved bool, info os.FileInfo, out []byte) {
	eol, bom, _ := previewEOL(out)
	a := fsPreviewSaveAnswer{Saved: saved, Noop: !saved, SHA256: previewSHA(out), MtimeNS: info.ModTime().UnixNano(), Size: int64(len(out)), EOL: eol, HasBOM: bom}
	if previewEditKind(rel) == "markdown" {
		a.RenderedHTML = string(wswhiteboard.RenderText(string(out), previewEditTargets(root, replyID, rel, session)))
	} else {
		a.HighlightedLines = fsHighlightedLines(rel, out)
	}
	writeJSON(w, 200, a)
}

func (d *Daemon) handleFSSave(w http.ResponseWriter, r *http.Request, replyID string) {
	if !d.fsWritePreview(w, r) {
		return
	}
	var req fsPreviewEditRequest
	if !decodePreviewEdit(w, r, &req) {
		return
	}
	rel, valid := cleanPreviewPath(req.Path)
	if !valid {
		previewEditError(w, 400, "invalid relative path", "")
		return
	}
	viewer := d.fileViewer(r)
	root, session, ok := d.previewEditRoot(w, viewer, replyID, req.Root, true)
	if !ok {
		return
	}
	defer d.beginFSGitMarksWrite()()
	savePreviewFile(w, r, viewer, replyID, root, rel, session, req, true)
}

// References include waiters, so an entry cannot be removed while another
// save is waiting on it. Idle targets consume no daemon-lifetime memory.
var previewSaveLocks = struct {
	sync.Mutex
	entries map[string]*previewSaveLock
}{entries: make(map[string]*previewSaveLock)}

type previewSaveLock struct {
	sync.Mutex
	refs int
}

func lockPreviewSave(target string) func() {
	key := filepath.Clean(target)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	previewSaveLocks.Lock()
	entry := previewSaveLocks.entries[key]
	if entry == nil {
		entry = &previewSaveLock{}
		previewSaveLocks.entries[key] = entry
	}
	entry.refs++
	previewSaveLocks.Unlock()
	entry.Lock()
	return func() {
		entry.Unlock()
		previewSaveLocks.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(previewSaveLocks.entries, key)
		}
		previewSaveLocks.Unlock()
	}
}

func savePreviewFile(w http.ResponseWriter, r *http.Request, viewer fileViewerPolicy, replyID, root, rel string, session bool, req fsPreviewEditRequest, retry bool) {
	target, reason := previewEditLocation(viewer.newDenySet(), root, rel)
	if reason != "" {
		previewPolicyError(w, reason)
		return
	}
	unlock := lockPreviewSave(target)
	defer unlock()
	savePreviewFileAttempt(w, r, viewer, replyID, root, rel, session, req, retry, nil)
}

// A force request may retry once after an external replacement, re-reading
// its EOL/BOM and permissions. Continued churn returns a fresh conflict rather
// than spinning or applying conventions from a superseded file. Every recheck,
// including the retry's, builds a fresh set under the viewer's policy.
func savePreviewFileAttempt(w http.ResponseWriter, r *http.Request, viewer fileViewerPolicy, replyID, root, rel string, session bool, req fsPreviewEditRequest, retry bool, beforeReplace func()) {
	f, info, target, ok := openPreviewEdit(w, r, viewer, root, rel)
	if !ok {
		return
	}
	var cur []byte
	if f != nil {
		var err error
		cur, err = io.ReadAll(io.LimitReader(f, fileViewMax+1))
		// Windows cannot replace a file while the read handle is open.
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			previewIOError(w, err)
			return
		}
		if len(cur) > fileViewMax {
			previewPolicyError(w, "too_large")
			return
		}
		if !viewableText(cur) {
			previewPolicyError(w, "binary")
			return
		}
	}
	if !req.Force && (info == nil || req.ExpectedSHA256 == "" || !strings.EqualFold(req.ExpectedSHA256, previewSHA(cur))) {
		previewConflict(w, info, cur)
		return
	}
	_, bom, crlf := previewEOL(cur)
	text := strings.ReplaceAll(req.Content, "\r\n", "\n")
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if bom {
		text = "\xef\xbb\xbf" + text
	}
	out := []byte(text)
	if len(out) > fileViewMax {
		previewPolicyError(w, "too_large")
		return
	}
	if info != nil && bytes.Equal(cur, out) {
		previewSaveAnswer(w, root, replyID, rel, session, false, info, cur)
		return
	}
	parent := filepath.Dir(target)
	parentInfo, err := os.Stat(parent)
	if err != nil {
		previewIOError(w, err)
		return
	}
	if !parentInfo.IsDir() {
		previewEditError(w, 404, "parent folder is unavailable", "")
		return
	}
	tmp, err := os.CreateTemp(parent, ".ws-preview-*")
	if err != nil {
		previewIOError(w, err)
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	mode := fs.FileMode(0o644)
	if info != nil {
		mode = info.Mode().Perm()
	}
	err = tmp.Chmod(mode)
	if err == nil {
		_, err = tmp.Write(out)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		previewIOError(w, err)
		return
	}
	if beforeReplace != nil {
		beforeReplace()
	}
	// Recheck both the final entry and every parent immediately before rename.
	now, statErr := os.Lstat(target)
	if statErr == nil && now.Mode()&os.ModeSymlink != 0 {
		previewPolicyError(w, "symlink_escape")
		return
	}
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		previewIOError(w, statErr)
		return
	}
	checked, reason := previewEditLocation(viewer.newDenySet(), root, rel)
	if reason != "" {
		previewPolicyError(w, reason)
		return
	}
	if !sameLocalSpelling(checked, target) {
		previewPolicyError(w, "symlink_escape")
		return
	}
	changed := info == nil && statErr == nil || info != nil && (statErr != nil || !samePlanned(now, info))
	if changed {
		if req.Force && info != nil && retry {
			// Release this attempt's sibling before starting the bounded retry.
			if err := os.Remove(tmpPath); err != nil {
				previewIOError(w, err)
				return
			}
			savePreviewFileAttempt(w, r, viewer, replyID, root, rel, session, req, false, beforeReplace)
			return
		}
		latest, latestInfo, _, ok := openPreviewEdit(w, r, viewer, root, rel)
		if !ok {
			return
		}
		var data []byte
		if latest != nil {
			data, err = io.ReadAll(io.LimitReader(latest, fileViewMax+1))
			latest.Close()
			if err != nil {
				previewIOError(w, err)
				return
			}
		}
		previewConflict(w, latestInfo, data)
		return
	}
	if now != nil && (!now.Mode().IsRegular() || now.Mode().Perm()&0o222 == 0) {
		if !now.Mode().IsRegular() {
			previewPolicyError(w, "unsupported_kind")
		} else {
			previewPolicyError(w, "readonly_fs")
		}
		return
	}
	if err = wsstate.AtomicReplaceFile(tmpPath, target); err != nil {
		previewIOError(w, err)
		return
	}
	finalFile, _, final, contained := openContainedVia(root, rel, func(full, real string) bool {
		checked, reason := previewEditLocation(viewer.newDenySet(), root, rel)
		return reason == "" && sameLocalSpelling(checked, real) && sameLocalSpelling(real, target)
	}, viewer.newDenySet().opened)
	if !contained {
		previewPolicyError(w, "symlink_escape")
		return
	}
	finalFile.Close()
	previewSaveAnswer(w, root, replyID, rel, session, true, final, out)
}

func (d *Daemon) handleFSPreviewMarkdown(w http.ResponseWriter, r *http.Request, replyID string) {
	if !d.fsWritePreview(w, r) {
		return
	}
	var req fsPreviewEditRequest
	if !decodePreviewEdit(w, r, &req) {
		return
	}
	rel, valid := cleanPreviewPath(req.Path)
	if !valid {
		previewEditError(w, 400, "invalid relative path", "")
		return
	}
	if len(req.Content) > fileViewMax {
		previewPolicyError(w, "too_large")
		return
	}
	root, session, ok := d.previewMarkdownRoot(w, replyID, req.Root)
	if !ok {
		return
	}
	html := wswhiteboard.RenderText(req.Content, previewEditTargets(root, replyID, rel, session))
	writeJSON(w, 200, struct {
		HTML string `json:"html"`
	}{string(html)})
}

// Markdown drafts only render supplied text. Root spelling controls links and
// is deliberately lexical: no file or directory is accessed by this route.
func (d *Daemon) previewMarkdownRoot(w http.ResponseWriter, replyID, raw string) (root string, session, ok bool) {
	project := ""
	if replyID != LocalBrowseAnchor {
		if d.index == nil || !ValidReplyID(replyID) {
			fsNotFound(w)
			return
		}
		s, found := d.index.Session(replyID)
		if !found || s.Project == "" {
			fsNotFound(w)
			return
		}
		project = s.Project
	} else if raw == "" {
		previewEditError(w, 400, "an explicit root is required", "")
		return
	}
	root = filepath.Clean(project)
	if raw != "" {
		if !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) || !filepath.IsAbs(raw) {
			previewEditError(w, 400, "invalid absolute root", "")
			return "", false, false
		}
		root = filepath.Clean(raw)
	}
	return root, project != "" && sameLocalSpelling(root, filepath.Clean(project)), true
}

// Only static startup bases and their ancestor identities are cached. Root
// identities remain fresh so subst/firmlink spellings are expanded per request.
// Source and save never use this cache.
type previewPersistSnapshot struct {
	bases     []string
	ancestors map[string]os.FileInfo
}

var previewPersistCache = struct {
	sync.Mutex
	entries map[string]previewPersistSnapshot
}{entries: make(map[string]previewPersistSnapshot)}

func previewPersistGuard(homes []string, roots ...string) *persistGuard {
	keyParts := append([]string(nil), homes...)
	for _, name := range []string{"APPDATA", "PROGRAMDATA", "XDG_CONFIG_HOME"} {
		keyParts = append(keyParts, os.Getenv(name))
	}
	keyBytes, _ := json.Marshal(keyParts)
	key := string(keyBytes)
	previewPersistCache.Lock()
	snapshot, ok := previewPersistCache.entries[key]
	if !ok {
		snapshot = previewPersistSnapshot{persistBases(homes), make(map[string]os.FileInfo)}
		for _, base := range snapshot.bases {
			for dir := base; ; dir = filepath.Dir(dir) {
				if _, exists := snapshot.ancestors[dir]; !exists {
					snapshot.ancestors[dir], _ = os.Stat(dir)
				}
				if filepath.Dir(dir) == dir {
					break
				}
			}
		}
		if len(previewPersistCache.entries) >= 16 {
			clear(previewPersistCache.entries)
		}
		previewPersistCache.entries[key] = snapshot
	}
	previewPersistCache.Unlock()
	g := &persistGuard{}
	for _, base := range snapshot.bases {
		g.lower = append(g.lower, strings.ToLower(base))
	}
	seen := make(map[string]bool)
	for _, root := range roots {
		root = filepath.Clean(root)
		if seen[root] {
			continue
		}
		seen[root] = true
		info, err := os.Stat(root)
		if err != nil {
			continue
		}
		for _, base := range snapshot.bases {
			for dir := base; ; dir = filepath.Dir(dir) {
				if ancestor := snapshot.ancestors[dir]; ancestor != nil && os.SameFile(ancestor, info) {
					if rel, err := filepath.Rel(dir, base); err == nil {
						g.lower = append(g.lower, strings.ToLower(filepath.Join(root, rel)))
					}
				}
				if filepath.Dir(dir) == dir {
					break
				}
			}
		}
	}
	return g
}
