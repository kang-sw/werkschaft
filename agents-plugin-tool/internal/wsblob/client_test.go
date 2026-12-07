package wsblob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

const testID = "0123456789abcdef0123456789abcdef"

func testClient(t *testing.T, handler http.HandlerFunc, slot string, sleeps *[]time.Duration) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c, err := NewClient(server.URL, Credentials{HostID: "testhost", Token: "secret", SlotID: slot}, Options{
		Sleep: func(ctx context.Context, d time.Duration) error { *sleeps = append(*sleeps, d); return ctx.Err() },
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClientPutGetAndAuth(t *testing.T) {
	data := bytes.Repeat([]byte{9}, 123)
	for _, slot := range []string{"", "device-slot"} {
		t.Run("slot="+slot, func(t *testing.T) {
			var sleeps []time.Duration
			var puts, gets atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer secret" || r.Header.Get("X-WS-Host") != "testhost" || r.Header.Get("X-WS-Slot") != slot {
					t.Error("auth headers")
				}
				if r.URL.Path != "/v1/blobs/"+testID || r.URL.RawQuery != "" {
					t.Error("blob path")
				}
				for _, h := range []string{"CEK", "Nonce", "Name", "Mime", "Hash", "X-WS-CEK", "X-WS-Nonce"} {
					if r.Header.Get(h) != "" {
						t.Error("plaintext metadata leaked")
					}
				}
				if r.Method == http.MethodPut {
					attempt := puts.Add(1)
					b, err := io.ReadAll(r.Body)
					if err != nil || !bytes.Equal(b, data) || r.ContentLength != int64(len(data)) || r.Header.Get("Content-Type") != "application/octet-stream" {
						t.Error("PUT replay/length/body", err)
					}
					if attempt == 1 {
						w.WriteHeader(429)
						return
					}
					if attempt == 2 {
						w.WriteHeader(503)
						return
					}
					w.WriteHeader(201)
				} else {
					if gets.Add(1) == 1 {
						w.WriteHeader(503)
						return
					}
					w.Header().Set("Content-Length", strconv.Itoa(len(data)))
					w.Write(data)
				}
			}, slot, &sleeps)
			if err := c.Put(context.Background(), testID, bytes.NewReader(data), int64(len(data))); err != nil {
				t.Fatal(err)
			}
			body, err := c.Get(context.Background(), testID, int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(body)
			closeErr := body.Close()
			if err != nil || closeErr != nil || !bytes.Equal(got, data) {
				t.Fatal(err, closeErr)
			}
			if puts.Load() != 3 || gets.Load() != 2 {
				t.Fatal("attempt count")
			}
			want := []time.Duration{250 * time.Millisecond, 500 * time.Millisecond, 250 * time.Millisecond}
			if len(sleeps) != len(want) {
				t.Fatal(sleeps)
			}
			for i := range want {
				if sleeps[i] != want[i] {
					t.Fatal(sleeps)
				}
			}
		})
	}
}

func TestClientStatuses(t *testing.T) {
	for _, tc := range []struct {
		status   int
		want     error
		attempts int
	}{
		{404, ErrBlobNotFound, 1}, {409, ErrBlobExists, 1}, {413, ErrTooLarge, 1}, {401, nil, 1}, {429, nil, 4}, {503, nil, 4},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			var sleeps []time.Duration
			var calls atomic.Int32
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(tc.status) }, "", &sleeps)
			_, err := c.Get(context.Background(), testID, 16)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatal(err)
			}
			if int(calls.Load()) != tc.attempts || len(sleeps) != tc.attempts-1 {
				t.Fatal("retry bound", calls.Load(), sleeps)
			}
		})
	}
}

func TestClientPutConflicts(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{{409, ErrBlobExists}, {413, ErrTooLarge}} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			var sleeps []time.Duration
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status) }, "", &sleeps)
			if err := c.Put(context.Background(), testID, bytes.NewReader(make([]byte, 16)), 16); !errors.Is(err, tc.want) {
				t.Fatal(err)
			}
			if len(sleeps) != 0 {
				t.Fatal("retried permanent status")
			}
		})
	}
}

func TestClientHealth(t *testing.T) {
	for _, tc := range []struct {
		body  string
		blobs bool
		max   int64
		bad   bool
	}{
		{body: `{"blobs":true,"max_blob_bytes":26220800}`, blobs: true, max: 26220800},
		{body: `{"ok":true}`},
		{body: `{"blobs":false}`},
		{body: `{"blobs":"true"}`, bad: true},
		{body: `nope`, bad: true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			var sleeps []time.Duration
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/health" {
					t.Error(r.URL.Path)
				}
				io.WriteString(w, tc.body)
			}, "", &sleeps)
			blobs, max, err := c.Health(context.Background())
			if (err != nil) != tc.bad || blobs != tc.blobs || max != tc.max {
				t.Fatal(blobs, max, err)
			}
		})
	}
}

func TestClientDownloadLengths(t *testing.T) {
	for _, tc := range []struct {
		name        string
		declared    int
		actual      int
		headerError bool
		readError   bool
	}{
		{"header-short", 17, 17, true, false},
		{"header-long", 19, 19, true, false},
		{"body-short", 18, 17, false, true},
		{"chunked-short", -1, 17, false, true},
		{"chunked-long", -1, 19, false, true},
		{"chunked-exact", -1, 18, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sleeps []time.Duration
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.declared >= 0 {
					w.Header().Set("Content-Length", strconv.Itoa(tc.declared))
				} else {
					w.(http.Flusher).Flush()
				}
				w.Write(make([]byte, tc.actual))
			}, "", &sleeps)
			body, err := c.Get(context.Background(), testID, 18)
			if tc.headerError {
				if !errors.Is(err, ErrLength) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer body.Close()
			data, err := io.ReadAll(body)
			if (err != nil) != tc.readError {
				t.Fatal("read error", err)
			}
			if len(data) > 18 {
				t.Fatal("unbounded response")
			}
			if len(sleeps) != 0 {
				t.Fatal("body read retried")
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientNetworkRetryAndTimeout(t *testing.T) {
	calls := 0
	var sleeps []time.Duration
	c, err := NewClient("https://relay.example", Credentials{HostID: "host", Token: "token"}, Options{
		Sleep: func(ctx context.Context, d time.Duration) error { sleeps = append(sleeps, d); return nil },
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("missing request deadline")
			}
			if calls < 3 {
				return nil, errors.New("temporary network failure")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString("{}")), Header: make(http.Header)}, nil
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = c.Health(context.Background()); err != nil || calls != 3 || len(sleeps) != 2 {
		t.Fatal(err, calls, sleeps)
	}
	for size, want := range map[int64]time.Duration{0: 15 * time.Second, 1: 16 * time.Second, 262144: 16 * time.Second, 262145: 17 * time.Second, MaxBlobBytes: 116 * time.Second} {
		if got := RequestTimeout(size); got != want {
			t.Fatalf("timeout(%d)=%v want %v", size, got, want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err = c.Health(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal("request sent after cancel")
	}
}

func TestClientBackoffCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := NewClient("https://relay.example", Credentials{HostID: "host", Token: "token"}, Options{
		HTTPClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("network") })},
		Sleep:      func(ctx context.Context, _ time.Duration) error { cancel(); return ctx.Err() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = c.Health(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestClientURLAndLocalValidation(t *testing.T) {
	creds := Credentials{HostID: "host", Token: "token"}
	for _, base := range []string{"https://relay.example/base", "http://127.0.0.1:8080", "http://[::1]:8080", "http://127.0.0.2"} {
		if _, err := NewClient(base, creds, Options{}); err != nil {
			t.Fatal(base, err)
		}
	}
	for _, base := range []string{"", "http://localhost", "http://192.168.1.1", "ftp://relay.example", "https://user@relay.example", "https://relay.example?x=1", "https://relay.example?", "https://relay.example#", "https:relay.example", "wss://relay.example"} {
		if _, err := NewClient(base, creds, Options{}); err == nil {
			t.Fatal("accepted", base)
		}
	}
	if _, err := NewClient("https://relay.example", Credentials{}, Options{}); err == nil {
		t.Fatal("empty credentials")
	}
	c, err := NewClient("https://relay.example", creds, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "../health", "ABCDEF0123456789abcdef0123456789ab"} {
		if err := c.Put(context.Background(), id, bytes.NewReader(nil), 16); err == nil {
			t.Fatal(id)
		}
		if _, err := c.Get(context.Background(), id, 16); err == nil {
			t.Fatal(id)
		}
	}
	for _, size := range []int64{-1, 0, 15, MaxBlobBytes + 1} {
		if err := c.Put(context.Background(), testID, bytes.NewReader(nil), size); err == nil {
			t.Fatal(size)
		}
		if _, err := c.Get(context.Background(), testID, size); err == nil {
			t.Fatal(size)
		}
	}
}

func TestClientDoesNotRedirectCredentials(t *testing.T) {
	var called atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called.Store(true) }))
	defer target.Close()
	var sleeps []time.Duration
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }, "slot", &sleeps)
	if _, _, err := c.Health(context.Background()); err == nil {
		t.Fatal("redirect accepted")
	}
	if called.Load() {
		t.Fatal("forwarded credentials")
	}
}
