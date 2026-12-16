package wspiruntime

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	sdkEntry      = "pi-mux-host.mjs"
	maxAssetBytes = 16 << 20
)

//go:embed sdk/pi-mux-host.mjs.gz sdk/package.json.gz sdk/NOTICES.txt.gz sdk/quickjs.wasm.gz sdk/photon_rs_bg.wasm.gz
var sdkFS embed.FS

type sdkAsset struct {
	name   string
	size   int64
	digest []byte
}

type sdkManifest struct {
	id     string
	assets []sdkAsset
}

// Keep only the hashes and lengths resident. The content address covers
// every file, including WASM and notices, independently of gzip metadata.
var embeddedSDK = sync.OnceValues(func() (sdkManifest, error) {
	var manifest sdkManifest
	bundle := sha256.New()
	for _, name := range []string{sdkEntry, "package.json", "NOTICES.txt", "quickjs.wasm", "photon_rs_bg.wasm"} {
		h := sha256.New()
		n, err := inflate(name, h)
		if err != nil {
			return sdkManifest{}, err
		}
		digest := h.Sum(nil)
		manifest.assets = append(manifest.assets, sdkAsset{name, n, digest})
		fmt.Fprintf(bundle, "%s\x00%x\n", name, digest)
	}
	manifest.id = fmt.Sprintf("%x", bundle.Sum(nil))
	return manifest, nil
})

func inflate(name string, dst io.Writer) (int64, error) {
	file, err := sdkFS.Open("sdk/" + name + ".gz")
	if err != nil {
		return 0, err
	}
	defer file.Close()
	z, err := gzip.NewReader(file)
	if err != nil {
		return 0, err
	}
	defer z.Close()
	n, err := io.Copy(dst, io.LimitReader(z, maxAssetBytes+1))
	if err != nil {
		return 0, err
	}
	if n == 0 || n > maxAssetBytes {
		return 0, fmt.Errorf("invalid embedded asset size for %s", name)
	}
	return n, nil
}

// Keep one content address per manager. The directory includes the absolute
// cache root and manifest digest. Files follow the embedded manifest order.
type sdkVerification struct {
	dir   string
	files []os.FileInfo
}

func (v sdkVerification) matches(dir string, manifest sdkManifest) bool {
	root := filepath.Dir(dir)
	if v.dir != dir || !plainDir(filepath.Dir(root)) || !plainDir(root) || !plainDir(dir) {
		return false
	}
	for i, asset := range manifest.assets {
		info, err := os.Lstat(filepath.Join(dir, asset.name))
		if err != nil || !sameFile(v.files[i], info) {
			return false
		}
	}
	return true
}

// Bind the digest to the open file, never to a later stat of its path.
// The final manifest check also catches a rename during another file's read.
func (a sdkAsset) verify(path string, info os.FileInfo, open func(string) (*os.File, error)) os.FileInfo {
	if info == nil || !info.Mode().IsRegular() || info.Size() != a.size {
		return nil
	}
	f, err := open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil || !sameFile(info, before) {
		return nil
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, a.size+1))
	if err != nil || n != a.size || !bytes.Equal(h.Sum(nil), a.digest) {
		return nil
	}
	after, err := f.Stat()
	if err != nil || !sameFile(before, after) {
		return nil
	}
	return after
}

func (a sdkAsset) write(w io.Writer) error {
	_, err := inflate(a.name, w)
	return err
}

func plainDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir()
}

func prepareRoot(root string) error {
	for _, dir := range []string{filepath.Dir(root), root} {
		if plainDir(dir) {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if !plainDir(dir) {
			return fmt.Errorf("expected a real directory at %s", dir)
		}
	}
	return nil
}

// Bound cold extraction even when multiple managers share a cache root.
// Other processes only see complete bundles or atomic, per-file repairs.
// Leave prior content addresses in place for holders surviving an upgrade.
var extractionMu sync.Mutex

func (m *Manager) ensureSDK(root string) (string, error) {
	manifest, err := embeddedSDK()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, manifest.id)
	if m.verified.matches(dir, manifest) {
		return dir, nil
	}
	previous := m.verified
	m.verified = sdkVerification{}
	extractionMu.Lock()
	defer extractionMu.Unlock()
	if err := prepareRoot(root); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := manifest.publish(root, dir); err != nil && !plainDir(dir) { // Another process may have won publication.
			return "", err
		}
	case err != nil:
		return "", err
	case !info.IsDir():
		return "", fmt.Errorf("invalid SDK directory %s", dir)
	}
	next := sdkVerification{dir: dir, files: make([]os.FileInfo, len(manifest.assets))}
	for i, asset := range manifest.assets {
		path := filepath.Join(dir, asset.name)
		info, err := os.Lstat(path)
		if err == nil && previous.dir == dir && sameFile(previous.files[i], info) {
			next.files[i] = previous.files[i]
			continue
		}
		next.files[i] = asset.verify(path, info, m.openAsset)
		if next.files[i] == nil {
			if err := atomicWrite(path, asset.write); err != nil {
				return "", err
			}
			info, err = os.Lstat(path)
			if err != nil {
				return "", err
			}
			next.files[i] = asset.verify(path, info, m.openAsset)
			if next.files[i] == nil {
				return "", fmt.Errorf("cannot verify repaired asset %s", asset.name)
			}
		}
	}
	if !next.matches(dir, manifest) {
		return "", errors.New("SDK changed during verification")
	}
	m.verified = next
	return dir, nil
}

func (manifest sdkManifest) publish(root, dir string) error {
	stage, err := os.MkdirTemp(root, ".sdk-")
	if err != nil {
		return err
	}
	defer removeAllWithRetry(stage)
	for _, asset := range manifest.assets {
		f, err := os.OpenFile(filepath.Join(stage, asset.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if err := asset.write(f); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	return renameDirWithRetry(stage, dir)
}

func atomicWrite(path string, write func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".write-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := write(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return wsstate.AtomicReplaceFile(tmp.Name(), path)
}
