package wsdashboard

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A blocked old GET must neither coalesce with nor overwrite a successor
// after redemption invalidation or a credential swap without account_id.
func TestCodexResetGetInvalidationFencesOldWork(t *testing.T) {
	for _, mode := range []string{"consume", "auth-swap"} {
		t.Run(mode, func(t *testing.T) {
			_, s, _, home := newCodexResetFixture(t)
			dir := filepath.Join(home, ".codex")
			writeCodexAuthToken(t, dir, "token-old", "")
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			var gets, posts atomic.Int32
			s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
				body := `{"available_count":1,"credits":[{"credit_id":"c1","status":"available"}]}`
				if r.Method == http.MethodPost {
					posts.Add(1)
					body = `{"outcome":"redeemed"}`
				} else {
					n := gets.Add(1)
					if n == 2 {
						close(entered)
						<-release
					}
					if n > 2 {
						body = `{"available_count":0,"credits":[]}`
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			if _, err := s.getCodexResetCredits(context.Background(), "default", false); err != nil {
				t.Fatal(err)
			}
			go func() { defer close(done); s.getCodexResetCredits(context.Background(), "default", true) }()
			wstestutil.WaitSignal(t, "old upstream GET blocked", entered)
			if mode == "consume" {
				outcome, snap, code, errCode := s.consumeCodexResetCredit(context.Background(), "default", "c1")
				if outcome != "redeemed" || snap.AvailableCount != 0 || code != 200 || errCode != "" {
					t.Fatalf("post-mutation snapshot: %s %+v %d %s", outcome, snap, code, errCode)
				}
			} else {
				writeCodexAuthToken(t, dir, "token-new", "")
				_, _, code, errCode := s.consumeCodexResetCredit(context.Background(), "default", "c1")
				if code != 409 || errCode != "credential_changed" || posts.Load() != 0 {
					t.Fatalf("changed credential posted: %d %s posts=%d", code, errCode, posts.Load())
				}
				snap, err := s.getCodexResetCredits(context.Background(), "default", false)
				if err != nil || snap.AvailableCount != 0 {
					t.Fatalf("joined old identity: %+v %v", snap, err)
				}
			}
			unblock()
			wstestutil.WaitSignal(t, "old GET completion", done)
			snap, err := s.getCodexResetCredits(context.Background(), "default", false)
			if err != nil || snap.AvailableCount != 0 {
				t.Fatalf("old GET republished: %+v %v", snap, err)
			}
		})
	}
}
