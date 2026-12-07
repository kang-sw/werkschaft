package wsblob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientPutAmbiguousConflict(t *testing.T) {
	data := bytes.Repeat([]byte("ciphertext"), 10000)
	for _, tc := range []struct {
		name, first, stored string
		wantGET             int32
		wantSuccess         bool
	}{
		{"lost-response", "drop", "same", 1, true},
		{"different", "drop", "different", 1, false},
		{"short", "drop", "short", 1, false},
		{"extra", "drop", "extra", 1, false},
		{"missing", "drop", "missing", 1, false},
		{"unreadable", "drop", "unreadable", 1, false},
		{"server-error", "server-error", "same", 1, true},
		{"initial-conflict", "conflict", "same", 0, false},
		{"rate-limit", "rate-limit", "same", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var puts, gets atomic.Int32
			var mu sync.Mutex
			var stored []byte
			var sleeps []time.Duration
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodPut {
					incoming, err := io.ReadAll(r.Body)
					if err != nil || !bytes.Equal(incoming, data) {
						t.Error("invalid PUT body", err)
					}
					if puts.Add(1) == 1 {
						stored = incoming
						switch tc.stored {
						case "different":
							stored[len(stored)-1] ^= 1
						case "short":
							stored = stored[:len(stored)-1]
						case "extra":
							stored = append(stored, 1)
						}
						switch tc.first {
						case "drop":
							conn, _, err := w.(http.Hijacker).Hijack()
							if err != nil {
								t.Error(err)
								return
							}
							_ = conn.Close()
							return
						case "server-error":
							w.WriteHeader(http.StatusServiceUnavailable)
							return
						case "rate-limit":
							w.WriteHeader(http.StatusTooManyRequests)
							return
						}
					}
					w.WriteHeader(http.StatusConflict)
					return
				}
				gets.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/v1/blobs/"+testID {
					t.Error("invalid verification request", r.Method, r.URL.Path)
				}
				if tc.stored == "missing" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if tc.stored == "unreadable" {
					w.Header().Set("Content-Length", strconv.Itoa(len(stored)))
					_, _ = w.Write(stored[:len(stored)-1])
					return
				}
				// Chunked lengths exercise the length-checking stream as well as
				// comparing the last byte beyond the bounded comparison buffer.
				w.(http.Flusher).Flush()
				_, _ = w.Write(stored)
			}, "", &sleeps)
			err := c.Put(context.Background(), testID, bytes.NewReader(data), int64(len(data)))
			if tc.wantSuccess {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrBlobExists) {
				t.Fatalf("want ErrBlobExists, got %v", err)
			}
			wantPUT := int32(2)
			if tc.first == "conflict" {
				wantPUT = 1
			}
			if puts.Load() != wantPUT || gets.Load() != tc.wantGET {
				t.Fatalf("PUT=%d GET=%d", puts.Load(), gets.Load())
			}
			if tc.wantSuccess {
				// Ambiguity belongs to one Put call, never to the client or ID.
				err = c.Put(context.Background(), testID, bytes.NewReader(data), int64(len(data)))
				if !errors.Is(err, ErrBlobExists) || gets.Load() != tc.wantGET {
					t.Fatalf("initial conflict after recovery: %v GET=%d", err, gets.Load())
				}
			}
		})
	}
}
