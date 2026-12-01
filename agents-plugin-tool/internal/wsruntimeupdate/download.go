package wsruntimeupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	maxManifestBytes  = 1 << 20
	maxSignatureBytes = 16 << 10
	maxArchiveBytes   = 256 << 20
	manifestTimeout   = 30 * time.Second
	archiveTimeout    = 300 * time.Second
	maxRedirects      = 10
)

// checkURL allows https everywhere and plain http only for loopback hosts,
// so local feeds work without weakening remote transport security.
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid runtime update URL %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("runtime update URL must use https: %s", u.Redacted())
	default:
		return fmt.Errorf("unsupported runtime update URL scheme: %s", u.Redacted())
	}
}

func newHTTPClient(base *http.Client) *http.Client {
	client := &http.Client{}
	if base != nil {
		client.Transport = base.Transport
		client.Jar = base.Jar
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		return checkURL(req.URL.String())
	}
	return client
}

func get(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	if err := checkURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: HTTP %d", redact(rawURL), resp.StatusCode)
	}
	return resp, nil
}

func redact(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Redacted()
	}
	return raw
}

// fetchBytes downloads a small document, refusing more than limit bytes.
func fetchBytes(ctx context.Context, client *http.Client, rawURL string, limit int64, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	resp, err := get(ctx, client, rawURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", redact(rawURL), limit)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", redact(rawURL), err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", redact(rawURL), limit)
	}
	return body, nil
}

// downloadArchive streams the archive into a temp file in dir while hashing
// it, then checks the digest and size against the signed entry. The caller
// removes the returned file.
func downloadArchive(ctx context.Context, client *http.Client, dir string, entry PlatformEntry, limit int64) (string, error) {
	if entry.Size > 0 && entry.Size < limit {
		limit = entry.Size
	}
	ctx, cancel := context.WithTimeout(ctx, archiveTimeout)
	defer cancel()
	resp, err := get(ctx, client, entry.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength > limit {
		return "", fmt.Errorf("runtime archive is larger than %d bytes", limit)
	}
	file, err := os.CreateTemp(dir, downloadPrefix+"*.tmp")
	if err != nil {
		return "", err
	}
	path := file.Name()
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, limit+1))
	closeErr := file.Close()
	fail := func(err error) (string, error) {
		os.Remove(path)
		return "", err
	}
	switch {
	case copyErr != nil:
		return fail(fmt.Errorf("download runtime archive: %w", copyErr))
	case closeErr != nil:
		return fail(closeErr)
	case written > limit:
		return fail(fmt.Errorf("runtime archive is larger than %d bytes", limit))
	case entry.Size > 0 && written != entry.Size:
		return fail(fmt.Errorf("runtime archive size %d does not match signed size %d", written, entry.Size))
	}
	if sum := hex.EncodeToString(hash.Sum(nil)); sum != entry.SHA256 {
		return fail(fmt.Errorf("runtime archive sha256 %s does not match signed %s", sum, entry.SHA256))
	}
	return path, nil
}
