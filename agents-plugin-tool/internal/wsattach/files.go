package wsattach

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

type Snapshot struct {
	Path, SHA256               string
	Size                       int64
	Mime, Kind, Name, ThumbB64 string
}

// TakeSnapshot owns the copy; the caller owns and closes res.File. The resulting
// blob (storage type 5) is removed by the transfer's lifecycle, not by this API.
func TakeSnapshot(res Resolved, dir string) (out Snapshot, err error) {
	if err = os.MkdirAll(dir, 0700); err != nil {
		return out, err
	}
	f, err := os.CreateTemp(dir, "attach-*")
	if err != nil {
		return out, err
	}
	defer func() {
		_ = f.Close()
		if err != nil {
			_ = os.Remove(f.Name())
		}
	}()
	h := sha256.New()
	// SectionReader neither shares a seek offset nor consults the source again
	// after the copy. One extra byte detects a source that grew after Resolve.
	n, err := io.Copy(io.MultiWriter(f, h), io.NewSectionReader(res.File, 0, MaxPlaintext+1))
	if err != nil {
		return out, err
	}
	if n > MaxPlaintext {
		return out, rejected(res.Name, "too large (max 25 MiB)")
	}
	var first [512]byte
	nfirst, readErr := f.ReadAt(first[:], 0)
	if readErr != nil && readErr != io.EOF {
		return out, readErr
	}
	out = Snapshot{Path: f.Name(), SHA256: hex.EncodeToString(h.Sum(nil)), Size: n, Name: SanitizeName(res.Name), Mime: Sniff(first[:nfirst])}
	out.Kind = Kind(out.Mime)
	out.ThumbB64 = base64.StdEncoding.EncodeToString(Thumbnail(f, out.Mime))
	// Flush on the writable descriptor: Windows rejects Sync on os.Open handles.
	if err = f.Sync(); err != nil {
		return out, err
	}
	err = f.Close()
	return out, err
}

var extensionPattern = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

func stageExtension(name, mime string) string {
	switch mime {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(SanitizeName(name)), "."))
	if extensionPattern.MatchString(ext) {
		return ext
	}
	return "bin"
}

// Stage publishes a complete receiver blob with an atomic replacement on retry.
// The trusted caller supplies the inbox and verified plaintext, never a wire path.
func Stage(inboxDir, jobID string, idx int, name, mime string, src io.Reader) (path string, err error) {
	if idx < 1 || idx > MaxAttachments {
		return "", rejected(name, "too many attachments (max 8)")
	}
	dir := wsinbox.AttachmentsDir(inboxDir)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	h := sha256.Sum256([]byte(jobID))
	dest := filepath.Join(dir, fmt.Sprintf("%x-r%d.%s", h[:8], idx, stageExtension(name, mime)))
	f, err := os.CreateTemp(dir, ".remote-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	n, err := io.Copy(f, io.LimitReader(src, MaxPlaintext+1))
	if err != nil {
		return "", err
	}
	if n > MaxPlaintext {
		return "", rejected(name, "too large (max 25 MiB)")
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), dest); err != nil {
		return "", err
	}
	return dest, nil
}
