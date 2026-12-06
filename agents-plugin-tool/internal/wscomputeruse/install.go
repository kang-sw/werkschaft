package wscomputeruse

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const PinnedVersion = "0.2.1"
const defaultBaseURL = "https://github.com/kang-sw/gotto-hando/releases/download/v" + PinnedVersion + "/"

var embeddedDigests = map[string]string{
	"gotto-hando-darwin-amd64":      "f4b03cdc2240df6be9f871c6c22b608d9335eb0635cbad0a973d68321f0f2a85",
	"gotto-hando-darwin-arm64":      "5728b3ca10d8952c79903d51b7c943b8e755c0cdd8e5fd688bd6262a85218b05",
	"gotto-hando-windows-amd64.exe": "82432d255775eb56e3e72d5a0a269bc2b460e5874629b49781a031a623c5bd04",
}

type installer struct {
	client       *http.Client
	goos, goarch string
	digests      map[string]string
}

func (m *Manager) installConfig() installer {
	if m.installer != nil {
		return *m.installer
	}
	return installer{client: &http.Client{Timeout: 2 * time.Minute}, goos: runtime.GOOS, goarch: runtime.GOARCH, digests: embeddedDigests}
}
func secureURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("Computer Use downloads require HTTPS at every hop: %q", raw)
	}
	return u, nil
}
func httpsClient(original *http.Client) *http.Client {
	client := *original
	old := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if _, err := secureURL(req.URL.String()); err != nil {
			return err
		}
		if len(via) >= 10 {
			return fmt.Errorf("too many HTTPS redirects")
		}
		if old != nil {
			return old(req, via)
		}
		return nil
	}
	return &client
}
func fetch(ctx context.Context, client *http.Client, raw string, dst io.Writer, limit int64) error {
	if _, err := secureURL(raw); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", raw, resp.StatusCode)
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return fmt.Errorf("download exceeds %d bytes", limit)
	}
	return nil
}
func checksumMatches(sums, asset, digest string) error {
	found := false
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if strings.TrimPrefix(fields[1], "*") == asset {
			if found || strings.ToLower(fields[0]) != digest {
				return fmt.Errorf("SHA256SUMS does not match embedded digest for %s", asset)
			}
			found = true
		}
	}
	if !found {
		return fmt.Errorf("SHA256SUMS missing %s", asset)
	}
	return nil
}

// Install stages and verifies a pinned executable before atomically publishing
// its version directory. No download or checksum can modify the current binary.
func (m *Manager) Install(ctx context.Context, cacheRoot, mirrorURL string) (status Status, err error) {
	m.init()
	m.installMu.Lock()
	defer m.installMu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.installErrors == nil {
			m.installErrors = make(map[string]string)
		}
		if err != nil {
			m.installErrors[cacheRoot] = err.Error()
		} else {
			delete(m.installErrors, cacheRoot)
		}
		m.mu.Unlock()
		if err != nil {
			status = Status{PinnedVersion: PinnedVersion, Error: err.Error()}
		}
	}()
	if err = context.Cause(ctx); err != nil {
		return status, err
	}
	cfg := m.installConfig()
	asset := assetName(cfg.goos, cfg.goarch)
	digest, ok := cfg.digests[asset]
	if !ok {
		return status, fmt.Errorf("no pinned gotto-hando binary for %s/%s; set computer_use.gotto_hando_path", cfg.goos, cfg.goarch)
	}
	if cacheRoot == "" {
		return status, fmt.Errorf("Computer Use cache root is required")
	}
	base := mirrorURL
	if base == "" {
		base = defaultBaseURL
	}
	baseURL, err := secureURL(base)
	if err != nil {
		return status, err
	}
	if baseURL.RawQuery != "" {
		return status, fmt.Errorf("Computer Use mirror URL must be an HTTPS directory without a query")
	}
	base = strings.TrimRight(base, "/") + "/"
	parent := filepath.Join(cacheRoot, "tools", "gotto-hando")
	final := filepath.Join(parent, PinnedVersion)
	target := filepath.Join(final, asset)
	if info, e := os.Stat(target); e == nil && info.Mode().IsRegular() {
		return Status{Available: true, Path: target, Version: PinnedVersion, Source: "cache", PinnedVersion: PinnedVersion}, nil
	}
	client := httpsClient(cfg.client)
	var sums strings.Builder
	if err = fetch(ctx, client, base+"SHA256SUMS", &sums, 1024*1024); err != nil {
		return status, err
	}
	if err = checksumMatches(sums.String(), asset, digest); err != nil {
		return status, err
	}
	if err = os.MkdirAll(parent, 0700); err != nil {
		return status, err
	}
	stage, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return status, err
	}
	defer os.RemoveAll(stage)
	file, err := os.OpenFile(filepath.Join(stage, asset), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		return status, err
	}
	hash := sha256.New()
	downloadErr := fetch(ctx, client, base+asset, io.MultiWriter(file, hash), 256*1024*1024)
	if downloadErr == nil && hex.EncodeToString(hash.Sum(nil)) != digest {
		downloadErr = fmt.Errorf("downloaded binary SHA256 does not match embedded digest for %s", asset)
	}
	if downloadErr == nil {
		downloadErr = file.Sync()
	}
	closeErr := file.Close()
	if err = errors.Join(downloadErr, closeErr); err != nil {
		return status, err
	}
	if err = context.Cause(ctx); err != nil {
		return status, err
	}
	if err = os.Rename(stage, final); err != nil {
		return status, fmt.Errorf("publish verified gotto-hando: %w", err)
	}
	// Keep only complete version directories; never remove another install's stage.
	entries, readErr := os.ReadDir(parent)
	if readErr == nil {
		for _, e := range entries {
			if e.IsDir() && e.Name() != PinnedVersion && isVersionDir(e.Name()) {
				_ = os.RemoveAll(filepath.Join(parent, e.Name()))
			}
		}
	}
	return Status{Available: true, Path: target, Version: PinnedVersion, Source: "cache", PinnedVersion: PinnedVersion}, nil
}
func isVersionDir(s string) bool {
	var a, b, c int
	var tail string
	n, _ := fmt.Sscanf(s, "%d.%d.%d%s", &a, &b, &c, &tail)
	return n == 3 && a >= 0 && b >= 0 && c >= 0
}
