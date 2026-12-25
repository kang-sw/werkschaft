package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"
)

// The explorer's upload route: POST /s/<reply-id>/fs/upload?dest=<dir>
// [&root=<abs>], a multipart/form-data body, copies files from outside the
// browsing root into the folder dest: files and folders dropped from the OS
// file manager on the explorer (the desktop shell leaves OS drops to the
// page: its drag-drop handler is off) and files pasted into it. They come as
// bytes, so the outside source is only ever read, by the browser.
//
// The body's first part, "manifest", is JSON {"files": [{"path": <rel>,
// "size": n}...], "dirs": [<rel>...]}: every file and empty folder the
// upload creates, its path relative to dest with "/" between names. Then
// one "file" part per manifest file, in manifest order, carrying exactly
// size bytes. The gate is fs/copy's (fsWriteSession, fsWriteDest), and the
// whole manifest is checked before anything is written: 1 to
// fsUploadMaxFiles entries, at most fsUploadMaxBytes in all, every name a
// plain portable file name (no separator, control character, reserved
// Windows character or name, "." or ".."), no ".git" element, no denied
// path, nothing in an OS startup location. Each top-level entry claims its name or a " (n)" name (fs_write.go);
// below a folder the upload created, names are its own. A failure part way,
// a part longer or shorter than its size included, removes every entry the
// upload created. The answer is {"done": n, "renamed": k, "names": [...]}
// over the top-level entries.

const (
	// fsUploadMaxFiles bounds the files and folders one upload creates.
	fsUploadMaxFiles = 1000
	// fsUploadMaxBytes bounds the bytes of one upload's files.
	fsUploadMaxBytes = 1 << 30
	// fsUploadManifestLimit bounds the manifest part.
	fsUploadManifestLimit = 1 << 20
	// fsUploadMaxDepth bounds the names in one uploaded path.
	fsUploadMaxDepth = 64
	// fsUploadBodyLimit bounds the whole body: the files, the manifest, and
	// a part header for each file.
	fsUploadBodyLimit = fsUploadMaxBytes + fsUploadManifestLimit + fsUploadMaxFiles<<10
)

var (
	errUploadName = errors.New("every uploaded name must be a plain file name")
	errUploadSize = errors.New("a file part does not match its size")
	errUploadPart = errors.New("the body must hold the manifest and then one file part per file")
)

// uploadManifest is the upload's first part.
type uploadManifest struct {
	Files []struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	} `json:"files"`
	Dirs []string `json:"dirs"`
}

// windowsReserved reports a name Windows maps to a device (CON, NUL.txt,
// COM1, ...), in any case and with any extension.
func windowsReserved(name string) bool {
	base := strings.ToUpper(name)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimRight(base, " ")
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9'
}

// uploadName reports whether name is one plain, portable file name.
func uploadName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 || !utf8.ValidString(name) || strings.TrimRight(name, ". ") != name {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:*?"<>|`, r) {
			return false
		}
	}
	return runtime.GOOS != "windows" || !windowsReserved(name)
}

// uploadPath splits the manifest path p into its names, checked: under the
// denylist and outside every startup location (guard), as every folder the
// path names and the entry itself lie at or above it.
func uploadPath(deny *denySet, guard *persistGuard, dest, p string) ([]string, error) {
	if p == "" || len(p) > openTargetMax {
		return nil, errUploadName
	}
	if gitSegment(p) {
		return nil, errWriteGit
	}
	names := strings.Split(p, "/")
	if len(names) > fsUploadMaxDepth {
		return nil, errUploadName
	}
	for _, n := range names {
		if !uploadName(n) {
			return nil, errUploadName
		}
	}
	full := filepath.Join(dest, filepath.Join(names...))
	if deny.lexical(full) {
		return nil, errWriteDenied
	}
	if guard.blocks(full, false) {
		return nil, errWritePersist
	}
	return names, nil
}

// plan checks the whole manifest and returns the files' and folders' names.
func (m *uploadManifest) plan(deny *denySet, guard *persistGuard, dest string) (files, dirs [][]string, err error) {
	n := len(m.Files) + len(m.Dirs)
	if n == 0 {
		return nil, nil, errUploadPart
	}
	if n > fsUploadMaxFiles {
		return nil, nil, errWriteTooLarge
	}
	var total int64
	for _, f := range m.Files {
		if f.Size < 0 {
			return nil, nil, errUploadSize
		}
		if total += f.Size; total > fsUploadMaxBytes {
			return nil, nil, errWriteTooLarge
		}
		names, err := uploadPath(deny, guard, dest, f.Path)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, names)
	}
	for _, d := range m.Dirs {
		names, err := uploadPath(deny, guard, dest, d)
		if err != nil {
			return nil, nil, err
		}
		dirs = append(dirs, names)
	}
	return files, dirs, nil
}

// uploader creates one upload's entries in dest.
type uploader struct {
	dest    string
	tops    map[string]string // a top-level folder's name as sent -> the folder made for it
	created []string          // every top-level entry made, for the rollback
	made    []string          // every folder and file this upload created, in order
	names   []string
	renamed int
}

func (u *uploader) record(name, path string) {
	u.created = append(u.created, path)
	u.names = append(u.names, filepath.Base(path))
	if filepath.Base(path) != name {
		u.renamed++
	}
}

// folder is the folder the upload made for the names of a path below its
// top-level folder names[0], made now if needed.
func (u *uploader) folder(names []string) (string, error) {
	top, ok := u.tops[names[0]]
	if !ok {
		var err error
		if top, err = mkdirUnique(u.dest, names[0], 0o777); err != nil {
			return "", err
		}
		u.tops[names[0]] = top
		u.record(names[0], top)
		u.made = append(u.made, top)
	}
	dir := top
	for _, n := range names[1:] {
		dir = filepath.Join(dir, n)
		err := os.Mkdir(dir, 0o777)
		if err == nil {
			u.made = append(u.made, dir)
			continue
		}
		if info, serr := os.Lstat(dir); !errors.Is(err, fs.ErrExist) || serr != nil || !info.IsDir() {
			return "", err
		}
	}
	return dir, nil
}

// file creates the file names and fills it with exactly size bytes of body,
// stopping once ctx is done.
func (u *uploader) file(ctx context.Context, names []string, size int64, body io.Reader) error {
	parent := u.dest
	if len(names) > 1 {
		var err error
		if parent, err = u.folder(names[:len(names)-1]); err != nil {
			return err
		}
	}
	out, path, err := createUnique(parent, names[len(names)-1], 0o666)
	if err != nil {
		return err
	}
	u.made = append(u.made, path)
	if len(names) == 1 {
		u.record(names[0], path)
	}
	n, err := copyCtx(ctx, out, io.LimitReader(body, size+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = errUploadSize
	}
	return err
}

// rollback removes what the upload made, in reverse order: a file, then a
// folder only once empty, so a file another writer put inside a folder it
// made stays, with the folders holding it (the rule of removePlanned).
func (u *uploader) rollback() {
	for i := len(u.made) - 1; i >= 0; i-- {
		os.Remove(u.made[i])
	}
}

// handleFSUpload serves the upload route of one session.
func (d *Daemon) handleFSUpload(w http.ResponseWriter, r *http.Request, replyID string) {
	project, ok := d.fsWriteSession(w, r, replyID)
	if !ok {
		return
	}
	if r.ContentLength > fsUploadBodyLimit {
		http.Error(w, errWriteTooLarge.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, fsUploadBodyLimit)
	deny := d.fileViewer(r).newDenySet()
	q := r.URL.Query()
	root, ok := fsWriteRoot(w, deny, project, q.Get("root"))
	if !ok {
		return
	}
	dest, guard, ok := fsWriteDest(w, deny, root, q.Get("dest"))
	if !ok {
		return
	}
	ctx := r.Context()
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "the body must be multipart/form-data", http.StatusBadRequest)
		return
	}
	part, err := mr.NextPart()
	if err != nil || part.FormName() != "manifest" {
		http.Error(w, errUploadPart.Error(), http.StatusBadRequest)
		return
	}
	var m uploadManifest
	if err := json.NewDecoder(io.LimitReader(part, fsUploadManifestLimit)).Decode(&m); err != nil {
		http.Error(w, "malformed manifest", http.StatusBadRequest)
		return
	}
	files, dirs, err := m.plan(deny, guard, dest)
	if err != nil {
		status := writeStatus(err)
		if status == http.StatusInternalServerError {
			status = http.StatusBadRequest
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer d.beginFSGitMarksWrite()()
	u := &uploader{dest: dest, tops: map[string]string{}}
	fail := func(err error, status int) {
		u.rollback()
		fmt.Fprintf(d.log, "dashboard: file upload: %v\n", err)
		http.Error(w, writeCause(err).Error(), status)
	}
	for _, names := range dirs {
		if _, err := u.folder(names); err != nil {
			fail(err, writeStatus(err))
			return
		}
	}
	for i, names := range files {
		if err := ctx.Err(); err != nil {
			fail(err, http.StatusInternalServerError)
			return
		}
		part, err := mr.NextPart()
		if err != nil || part.FormName() != "file" {
			if err == nil || errors.Is(err, io.EOF) {
				err = errUploadPart
			}
			status := writeStatus(err)
			if status == http.StatusInternalServerError {
				status = http.StatusBadRequest
			}
			fail(err, status)
			return
		}
		if err := u.file(ctx, names, m.Files[i].Size, part); err != nil {
			status := writeStatus(err)
			if errors.Is(err, errUploadSize) {
				status = http.StatusBadRequest
			}
			fail(err, status)
			return
		}
	}
	writeFSJSON(w, false, fsWriteResult{Done: len(u.created), Renamed: u.renamed, Names: u.names})
}
