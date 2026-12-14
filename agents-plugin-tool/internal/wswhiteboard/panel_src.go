package wswhiteboard

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// panelSourceExts are the file types a wb:panel src may name: the panel
// payload types (Markdown with inline HTML) and SVG.
var panelSourceExts = map[string]bool{".html": true, ".htm": true, ".svg": true, ".md": true}

// panelSrcBeforeOpen is an optional test seam invoked between pre-open
// component validation and opening the file so tests can exercise TOCTOU swaps.
var panelSrcBeforeOpen func()

// ReadPanelSource returns the content of the file a wb:panel src="path"
// names, read once at update time. A relative path resolves against root,
// the session's project root (the root board images resolve against); an
// absolute path is accepted only inside root. A path that leaves root
// lexically, one with a symlink or junction anywhere below root, a missing
// or non-regular file, an extension other than .html, .htm, .svg or .md, and
// a file over MaxPanelBytes are refused with a reason naming what failed. At
// most MaxPanelBytes+1 bytes are read. The caller applies the panel payload
// rules (UTF-8, full document) to the result.
func ReadPanelSource(root, path string) (string, error) {
	return readBoundedSource(root, path, panelSourceExts, "only .html, .htm, .svg and .md files can be a panel source", MaxPanelBytes, sourceTooLarge)
}

const chartMaxBytes = 256 * 1024

// readChartSource snapshots a reserved JSON file; no reservation survives the read.
func readChartSource(env Env, path string) (string, error) {
	root := env.SourceRoot
	var release func()
	var err error
	if env.ResolveChartSource != nil {
		root, path, release, err = env.ResolveChartSource(path)
		if err != nil {
			if release != nil {
				release()
			}
			return "", err
		}
	}
	text, err := readBoundedSource(root, path, map[string]bool{".json": true}, "only .json files can be a chart source", chartMaxBytes, "the file exceeds 256 KiB")
	if release != nil {
		release()
	}
	if err != nil {
		return "", err
	}
	if !utf8.ValidString(text) {
		return "", errors.New("the chart source must be valid UTF-8")
	}
	return text, nil
}

// readBoundedSource shares the panel reader's full OS confinement chain.
// The raw byte limit is enforced before stripping an optional UTF-8 BOM.
func readBoundedSource(root, path string, extensions map[string]bool, extensionError string, maxBytes int, sizeError string) (string, error) {
	switch {
	case root == "":
		return "", errors.New("the session has no project root to read from")
	case path == "" || strings.TrimSpace(path) == "":
		return "", errors.New("the path is empty")
	case strings.ContainsRune(path, 0):
		return "", errors.New("the path holds a NUL character")
	}
	root = filepath.Clean(root)
	abs := filepath.FromSlash(path)
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(root, abs)
	}
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil || !belowRoot(rel) {
		return "", fmt.Errorf("the path is outside the session root %s; keep the file inside it", root)
	}
	if !extensions[strings.ToLower(filepath.Ext(abs))] {
		return "", errors.New(extensionError)
	}
	linfo, err := checkPanelSourceComponents(root, rel)
	if err != nil {
		return "", err
	}
	if linfo.Size() > int64(maxBytes) {
		return "", errors.New(sizeError)
	}
	// On Windows an Lstat result carries no file identity until the first
	// SameFile call resolves it, by reopening the path. Resolve it now, so the
	// identity is the one just checked and a file swapped in before the open
	// below cannot lend its own to the comparison. A failed resolve leaves
	// the identity unresolved (a later SameFile would reopen the path, then
	// possibly a swapped-in file) and makes this self-comparison false, so it
	// is refused like any other change; elsewhere it is always true.
	if !os.SameFile(linfo, linfo) {
		return "", fmt.Errorf("the file changed while opening; keep the file inside the session root %s without symlinks or junctions", root)
	}
	if panelSrcBeforeOpen != nil {
		panelSrcBeforeOpen()
	}
	f, err := openPanelSourceFile(abs)
	if err != nil {
		if isSymlinkOpenErr(err) {
			return "", fmt.Errorf("%s is a symlink or junction; a panel source and the folders above it, below the session root %s, must be plain", filepath.ToSlash(rel), root)
		}
		if errors.Is(err, os.ErrNotExist) {
			return "", errors.New("no such file")
		}
		return "", fmt.Errorf("the file cannot be read: %v", err)
	}
	defer f.Close()

	// Validate the opened handle itself so a symlink or junction swapped in
	// between component checks and open cannot redirect reads outside root.
	finfo, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("the file cannot be read: %v", err)
	}
	if !finfo.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	if finfo.Size() > int64(maxBytes) {
		return "", errors.New(sizeError)
	}
	if !os.SameFile(linfo, finfo) {
		return "", fmt.Errorf("the file changed while opening; keep the file inside the session root %s without symlinks or junctions", root)
	}
	if err := verifyPanelSourceHandle(f, root); err != nil {
		return "", err
	}
	afterInfo, err := checkPanelSourceComponents(root, rel)
	if err != nil {
		return "", err
	}
	if !os.SameFile(finfo, afterInfo) {
		return "", fmt.Errorf("the file changed while opening; keep the file inside the session root %s without symlinks or junctions", root)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("the file cannot be read: %v", err)
	}
	realPath, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("the file cannot be read: %v", err)
	}
	realRel, err := filepath.Rel(realRoot, realPath)
	if err != nil || !belowRoot(realRel) {
		return "", fmt.Errorf("the path is outside the session root %s; keep the file inside it", root)
	}
	realInfo, err := os.Lstat(realPath)
	if err != nil {
		return "", fmt.Errorf("the file cannot be read: %v", err)
	}
	if !os.SameFile(finfo, realInfo) {
		return "", fmt.Errorf("the file changed while opening; keep the file inside the session root %s without symlinks or junctions", root)
	}

	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return "", fmt.Errorf("the file cannot be read: %v", err)
	}
	if len(data) > maxBytes {
		return "", errors.New(sizeError)
	}
	return strings.TrimPrefix(string(data), "\ufeff"), nil
}

// checkPanelSourceComponents Lstats every path component below root.
// Containment is checked on the lexical path, so no component below root may
// redirect it elsewhere: filepath.EvalSymlinks is not enough because on
// Windows (Go 1.23+) it does not resolve junctions (mount points) while
// os.Stat and os.Open follow them. A directory on the way and a regular file
// at the end are accepted; a symlink or junction (ModeSymlink or
// ModeIrregular) is refused wherever it sits, as is any non-regular final file
// (opening a FIFO would block the update call).
func checkPanelSourceComponents(root, rel string) (os.FileInfo, error) {
	parts := strings.Split(rel, string(filepath.Separator))
	cur := root
	var info os.FileInfo
	var err error
	for i, part := range parts {
		cur = filepath.Join(cur, part)
		info, err = os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("no such file")
			}
			return nil, fmt.Errorf("the file cannot be read: %v", err)
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return nil, fmt.Errorf("%s is a symlink or junction; a panel source and the folders above it, below the session root %s, must be plain", strings.Join(parts[:i+1], "/"), root)
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, fmt.Errorf("%s is not a folder", strings.Join(parts[:i+1], "/"))
		}
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return info, nil
}

const sourceTooLarge = "the file exceeds 2 MiB; split it into several files and panels"

// belowRoot reports whether a filepath.Rel result names an entry strictly
// below its base.
func belowRoot(rel string) bool {
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
