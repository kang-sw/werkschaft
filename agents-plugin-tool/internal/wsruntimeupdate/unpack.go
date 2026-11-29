package wsruntimeupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// unpackLimits bound what one archive may expand into.
type unpackLimits struct {
	maxBytes   int64
	maxEntries int
}

var defaultUnpackLimits = unpackLimits{maxBytes: 1 << 30, maxEntries: 20000}

const maxEntryNameLength = 1024

// entryPath validates an archive member name and returns its slash-separated
// relative path; "" means the archive root itself and is skipped.
func entryPath(name string) (string, error) {
	clean := name
	for strings.HasPrefix(clean, "./") {
		clean = clean[2:]
	}
	clean = strings.TrimSuffix(clean, "/")
	if clean == "" || clean == "." {
		return "", nil
	}
	if len(name) > maxEntryNameLength || strings.HasPrefix(clean, "/") ||
		strings.ContainsAny(clean, "\\:\x00") {
		return "", fmt.Errorf("unsafe archive entry %q", name)
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("unsafe archive entry %q", name)
		}
		if windowsUnsafeSegment(part) {
			return "", fmt.Errorf("unsafe archive entry %q (name not portable to Windows)", name)
		}
	}
	return clean, nil
}

// windowsUnsafeSegment reports a path segment Windows would silently alter or
// open as a device: one ending in "." or " ", or whose base name (before the
// first ".", trailing spaces dropped, ASCII case-insensitive) is a reserved
// device name. Checked on every GOOS because a package is cross-platform.
func windowsUnsafeSegment(part string) bool {
	if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
		return true
	}
	base, _, _ := strings.Cut(part, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(base) < 4 || (base[:3] != "COM" && base[:3] != "LPT") {
		return false
	}
	switch suffix := base[3:]; suffix {
	case "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
		return true
	}
	return false
}

type extractor struct {
	root    string
	limits  unpackLimits
	entries int
	written int64
}

func (x *extractor) count() error {
	x.entries++
	if x.entries > x.limits.maxEntries {
		return fmt.Errorf("runtime archive has more than %d entries", x.limits.maxEntries)
	}
	return nil
}

func (x *extractor) dir(rel string) error {
	return os.MkdirAll(filepath.Join(x.root, filepath.FromSlash(rel)), 0o755)
}

func (x *extractor) file(rel string, executable bool, src io.Reader) error {
	target := filepath.Join(x.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if executable {
		mode = 0o755
	}
	// O_EXCL refuses duplicate (or case-folded duplicate) members.
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("extract %s: %w", rel, err)
	}
	remaining := x.limits.maxBytes - x.written
	n, copyErr := io.Copy(out, io.LimitReader(src, remaining+1))
	closeErr := out.Close()
	x.written += n
	if copyErr != nil {
		return fmt.Errorf("extract %s: %w", rel, copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if x.written > x.limits.maxBytes {
		return fmt.Errorf("runtime archive expands beyond %d bytes", x.limits.maxBytes)
	}
	return nil
}

// unpackArchive extracts archive (format tar.gz or zip) into the empty
// directory root, refusing links, devices and paths that leave root.
func unpackArchive(archive, format, root string, limits unpackLimits) error {
	x := &extractor{root: root, limits: limits}
	switch format {
	case formatTarGz:
		return x.tarGz(archive)
	case formatZip:
		return x.zip(archive)
	}
	return fmt.Errorf("unsupported runtime archive format %q", format)
}

func (x *extractor) tarGz(archive string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("runtime archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("runtime archive: %w", err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err := x.count(); err != nil {
			return err
		}
		rel, err := entryPath(hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if rel != "" {
				if err := x.dir(rel); err != nil {
					return err
				}
			}
		case tar.TypeReg, tar.TypeRegA: //nolint:staticcheck // TypeRegA is still written by old tar tools.
			if rel == "" {
				return fmt.Errorf("unsafe archive entry %q", hdr.Name)
			}
			if err := x.file(rel, hdr.Mode&0o111 != 0, tr); err != nil {
				return err
			}
		default:
			return fmt.Errorf("runtime archive entry %q is not a regular file or directory", hdr.Name)
		}
	}
}

func (x *extractor) zip(archive string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("runtime archive: %w", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if err := x.count(); err != nil {
			return err
		}
		rel, err := entryPath(f.Name)
		if err != nil {
			return err
		}
		mode := f.Mode()
		switch {
		case mode.IsDir() || strings.HasSuffix(f.Name, "/"):
			if rel != "" {
				if err := x.dir(rel); err != nil {
					return err
				}
			}
		case mode.IsRegular():
			if rel == "" {
				return fmt.Errorf("unsafe archive entry %q", f.Name)
			}
			if err := x.zipFile(f, rel, mode&0o111 != 0); err != nil {
				return err
			}
		default:
			return fmt.Errorf("runtime archive entry %q is not a regular file or directory", f.Name)
		}
	}
	return nil
}

func (x *extractor) zipFile(f *zip.File, rel string, executable bool) error {
	src, err := f.Open()
	if err != nil {
		return fmt.Errorf("extract %s: %w", rel, err)
	}
	defer src.Close()
	return x.file(rel, executable, src)
}
