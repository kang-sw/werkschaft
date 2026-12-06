package wsdashboard

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestCodexSlotReprobeRejectsReplacedIdentity(t *testing.T) {
	for _, mode := range []string{"removed", "replacement", "account-swap", "token-swap", "unchanged"} {
		t.Run(mode, func(t *testing.T) {
			_, s, slots, _ := newCodexResetFixture(t)
			dir := t.TempDir()
			account := "old-account"
			if mode == "token-swap" {
				account = ""
			}
			writeCodexAuthToken(t, dir, "old-token", account)
			if _, err := slots.AddSlot(wscred.AccountSlot{ID: "work", Harness: "codex", ConfigDir: dir}); err != nil {
				t.Fatal(err)
			}
			s.seedSlots()
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
				close(entered)
				<-release
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"plan_type":"plus","rate_limit":{"primary_window":{"used_percent":73,"limit_window_seconds":18000},"secondary_window":{"used_percent":41,"limit_window_seconds":604800}}}`))}, nil
			})
			published := false
			go func() { defer close(done); published = s.reprobeCodexSlotBypassDebounce(context.Background(), "work") }()
			defer func() { unblock(); wstestutil.WaitSignal(t, "probe joined", done) }()
			wstestutil.WaitSignal(t, "old identity request blocked", entered)
			switch mode {
			case "removed", "replacement":
				if err := slots.RemoveSlot("codex", "work"); err != nil {
					t.Fatal(err)
				}
				s.invalidateSlots()
				if mode == "replacement" {
					next := filepath.Join(t.TempDir(), "replacement")
					writeCodexAuthToken(t, next, "new-token", "new-account")
					if _, err := slots.AddSlot(wscred.AccountSlot{ID: "work", Harness: "codex", ConfigDir: next}); err != nil {
						t.Fatal(err)
					}
					s.invalidateSlots()
				}
			case "account-swap":
				writeCodexAuthToken(t, dir, "new-token", "new-account")
			case "token-swap":
				writeCodexAuthToken(t, dir, "new-token", "")
			}
			s.mu.Lock()
			histRev, fiveRev := s.hist.rev, s.codexHist.rev
			s.mu.Unlock()
			unblock()
			wstestutil.WaitSignal(t, "probe completed", done)
			s.mu.Lock()
			defer s.mu.Unlock()
			_, exists := s.slotSnapshots[slotKey{harness: "codex", slotID: "work"}]
			if mode == "unchanged" {
				if !published || !exists || s.hist.rev == histRev || s.codexHist.rev == fiveRev {
					t.Fatal("current slot did not publish preview and both history windows")
				}
			} else if published || exists || s.hist.rev != histRev || s.codexHist.rev != fiveRev {
				t.Fatalf("stale probe published=%v snapshot=%v history=%d/%d -> %d/%d", published, exists, histRev, fiveRev, s.hist.rev, s.codexHist.rev)
			}
		})
	}
}
