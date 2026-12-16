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

func (a sdkAsset) valid(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.size {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, a.size+1))
	return err == nil && n == a.size && bytes.Equal(h.Sum(nil), a.digest)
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

func ensureSDK(root string) (string, error) {
	manifest, err := embeddedSDK()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, manifest.id)
	extractionMu.Lock()
	defer extractionMu.Unlock()
	if err := prepareRoot(root); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := manifest.publish(root, dir); err == nil {
			return dir, nil
		} else if !plainDir(dir) { // Another process may have won publication.
			return "", err
		}
	case err != nil:
		return "", err
	case !info.IsDir():
		return "", fmt.Errorf("invalid SDK directory %s", dir)
	}
	for _, asset := range manifest.assets {
		path := filepath.Join(dir, asset.name)
		if !asset.valid(path) {
			if err := atomicWrite(path, asset.write); err != nil {
				return "", err
			}
		}
	}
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
