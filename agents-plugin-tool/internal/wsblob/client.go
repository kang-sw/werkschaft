package wsblob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	ErrBlobExists   = errors.New("wsblob: blob already exists")
	ErrBlobNotFound = errors.New("wsblob: blob not found or expired")
	blobIDPattern   = regexp.MustCompile("^[0-9a-f]{32}$")
)

type Credentials struct{ HostID, Token, SlotID string }
type Options struct {
	HTTPClient *http.Client
	// Sleep is injectable so retries can be tested without wall-clock delays.
	Sleep func(context.Context, time.Duration) error
}
type Client struct {
	base        string
	credentials Credentials
	http        *http.Client
	sleep       func(context.Context, time.Duration) error
}

func NewClient(base string, credentials Credentials, options Options) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || strings.Contains(base, "#") || u.Opaque != "" {
		return nil, errors.New("wsblob: invalid relay URL")
	}
	switch u.Scheme {
	case "https":
	case "http":
		ip, e := netip.ParseAddr(u.Hostname())
		if e != nil || !ip.IsLoopback() {
			return nil, errors.New("wsblob: plaintext relay requires literal loopback")
		}
	default:
		return nil, errors.New("wsblob: unsupported relay URL scheme")
	}
	if credentials.HostID == "" || credentials.Token == "" {
		return nil, errors.New("wsblob: host and token required")
	}
	hc := http.Client{}
	if options.HTTPClient != nil {
		hc = *options.HTTPClient
	}
	// Redirects must never forward bearer or host/slot credentials to another origin.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	sleep := options.Sleep
	if sleep == nil {
		sleep = sleepContext
	}
	return &Client{strings.TrimRight(u.String(), "/"), credentials, &hc, sleep}, nil
}

func sleepContext(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// RequestTimeout allows 15 seconds setup plus one second per started 256 KiB.
// It covers both headers and body; an earlier caller deadline still wins.
func RequestTimeout(size int64) time.Duration {
	return 15*time.Second + time.Duration((size+262143)/262144)*time.Second
}

// request retries at most three times (250ms, 500ms, 1s), only before returning
// a successful response body. Upload attempts reconstruct their section reader.
// The boolean records whether a PUT attempt may have committed without an ACK.
func (c *Client) request(ctx context.Context, method, path string, body io.ReaderAt, size int64, success int) (*http.Response, bool, error) {
	ambiguous := false
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, ambiguous, err
		}
		attemptCtx, cancel := context.WithTimeout(ctx, RequestTimeout(size))
		var reader io.Reader
		if body != nil {
			reader = io.NewSectionReader(body, 0, size)
		}
		req, err := http.NewRequestWithContext(attemptCtx, method, c.base+path, reader)
		if err != nil {
			cancel()
			return nil, ambiguous, err
		}
		req.Header.Set("Authorization", "Bearer "+c.credentials.Token)
		req.Header.Set("X-WS-Host", c.credentials.HostID)
		if c.credentials.SlotID != "" {
			req.Header.Set("X-WS-Slot", c.credentials.SlotID)
		}
		if method == http.MethodPut {
			req.ContentLength = size
			req.Header.Set("Content-Type", "application/octet-stream")
		}
		resp, err := c.http.Do(req)
		if err == nil && resp.StatusCode == success {
			resp.Body = &cancelBody{ReadCloser: resp.Body, cancel: cancel}
			return resp, ambiguous, nil
		}
		if method == http.MethodPut && (err != nil || resp != nil && resp.StatusCode >= 500) {
			ambiguous = true
		}
		retry := err != nil
		if resp != nil {
			status := resp.StatusCode
			resp.Body.Close()
			retry = status == 429 || status >= 500
			switch status {
			case 404:
				err = ErrBlobNotFound
			case 409:
				err = ErrBlobExists
			case 413:
				err = ErrTooLarge
			default:
				err = fmt.Errorf("wsblob: relay HTTP status %d", status)
			}
		}
		cancel()
		if !retry || attempt == 3 {
			return nil, ambiguous, err
		}
		if err = c.sleep(ctx, 250*time.Millisecond*time.Duration(1<<attempt)); err != nil {
			return nil, ambiguous, err
		}
	}
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelBody) Close() error { err := b.ReadCloser.Close(); b.cancel(); return err }

func (c *Client) Health(ctx context.Context) (blobs bool, maxBlobBytes int64, err error) {
	resp, _, err := c.request(ctx, http.MethodGet, "/v1/health", nil, 0, http.StatusOK)
	if err != nil {
		return false, 0, err
	}
	defer resp.Body.Close()
	var health struct {
		Blobs        bool  `json:"blobs"`
		MaxBlobBytes int64 `json:"max_blob_bytes"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&health); err != nil {
		return false, 0, err
	}
	return health.Blobs, health.MaxBlobBytes, nil
}

func (c *Client) Put(ctx context.Context, blobID string, body io.ReaderAt, size int64) error {
	if !blobIDPattern.MatchString(blobID) {
		return errors.New("wsblob: invalid blob ID")
	}
	if size > MaxBlobBytes {
		return ErrTooLarge
	}
	if size < TagSize || body == nil {
		return ErrLength
	}
	resp, ambiguous, err := c.request(ctx, http.MethodPut, "/v1/blobs/"+blobID, body, size, http.StatusCreated)
	if err != nil {
		// A retry can collide with this call's own committed upload. Only
		// identical ciphertext proves completion; an initial collision stays
		// an error even if it happens to contain identical bytes.
		if errors.Is(err, ErrBlobExists) && ambiguous && c.matchesCiphertext(ctx, blobID, body, size) {
			return nil
		}
		return err
	}
	return resp.Body.Close()
}

func (c *Client) matchesCiphertext(ctx context.Context, blobID string, local io.ReaderAt, size int64) (matches bool) {
	remote, err := c.Get(ctx, blobID, size)
	if err != nil {
		return false
	}
	defer func() {
		if remote.Close() != nil {
			matches = false
		}
	}()
	var got, want [32 * 1024]byte
	for offset := int64(0); offset < size; {
		n := min(int64(len(got)), size-offset)
		if _, err := io.ReadFull(remote, got[:n]); err != nil {
			return false
		}
		read, err := local.ReadAt(want[:n], offset)
		if int64(read) != n || err != nil && err != io.EOF || !bytes.Equal(got[:n], want[:n]) {
			return false
		}
		offset += n
	}
	// Get's length checker must also see EOF, including chunked responses
	// whose length was not declared in the headers.
	n, err := remote.Read(got[:1])
	return n == 0 && err == io.EOF
}

// Get returns a length-checking stream. Close it even if reading fails. No
// retries occur after return: replaying a partially consumed download is unsafe.
func (c *Client) Get(ctx context.Context, blobID string, expectedLen int64) (io.ReadCloser, error) {
	if !blobIDPattern.MatchString(blobID) {
		return nil, errors.New("wsblob: invalid blob ID")
	}
	if expectedLen < TagSize {
		return nil, ErrLength
	}
	if expectedLen > MaxBlobBytes {
		return nil, ErrTooLarge
	}
	resp, _, err := c.request(ctx, http.MethodGet, "/v1/blobs/"+blobID, nil, expectedLen, http.StatusOK)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength >= 0 && resp.ContentLength != expectedLen {
		resp.Body.Close()
		return nil, ErrLength
	}
	return &lengthBody{body: resp.Body, remaining: expectedLen}, nil
}

type lengthBody struct {
	body      io.ReadCloser
	remaining int64
}

func (b *lengthBody) Close() error { return b.body.Close() }
func (b *lengthBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.remaining == 0 {
		var extra [1]byte
		n, err := b.body.Read(extra[:])
		if n != 0 {
			return 0, ErrLength
		}
		return 0, err
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.body.Read(p)
	b.remaining -= int64(n)
	if err == io.EOF && b.remaining != 0 {
		err = ErrLength
	}
	return n, err
}
