package wsdashboard

import (
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// secretCacheIO sums every instrumented site so moving I/O into a different
// wrapper cannot hide a hot-path regression. Fixtures here have no background I/O.
func secretCacheIO() (reads, stats int64) {
	for site, n := range wsstate.FileIOCounters() {
		if !strings.HasPrefix(site, "file_io_site:") {
			continue
		}
		switch {
		case strings.HasSuffix(site, ":read_file"):
			reads += n
		case strings.HasSuffix(site, ":stat"):
			stats += n
		}
	}
	return reads, stats
}

// backdateSecret moves path's mtime past the read cache's racy window, as a
// secret minted on an earlier day is, and returns the stamp it set.
func backdateSecret(t *testing.T, path string, age time.Duration) time.Time {
	t.Helper()
	old := time.Now().Add(-age)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return old
}

// guardCode runs r through the access guard alone, in front of a handler that
// answers 204, and returns the status.
func guardCode(d *Daemon, r *http.Request) int {
	w := httptest.NewRecorder()
	d.accessGuard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(w, r)
	return w.Code
}

// secretCase is one credential the guard checks per request. refused is the
// status the guard answers when the secret file is unreadable.
type secretCase struct {
	name    string
	file    string
	cred    func(*testing.T, *Daemon) string
	req     func(cred string) *http.Request
	refused int
}

// secretCases are a local viewer's localhost cookie and a LAN viewer's LAN
// token.
func secretCases() []secretCase {
	return []secretCase{
		{
			name: "localhost", file: localhostSecretFile,
			cred: func(t *testing.T, d *Daemon) string { return authCookie(t, d).Value },
			req: func(cred string) *http.Request {
				r := authRequest(http.MethodGet, "/future-route", "")
				r.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cred})
				return r
			},
			refused: http.StatusUnauthorized,
		},
		{
			name: "LAN", file: LANTokenFileName,
			cred: func(t *testing.T, d *Daemon) string {
				t.Helper()
				token, err := d.lanToken()
				if err != nil {
					t.Fatal(err)
				}
				return token
			},
			req: func(cred string) *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/future-route", nil)
				r.RemoteAddr = "192.168.7.30:50000"
				r.Host = "192.168.7.20:43210"
				r.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: cred})
				return r
			},
			refused: http.StatusServiceUnavailable,
		},
	}
}

// useSecretClock installs a thread-safe clock before exercising the guard.
func useSecretClock(d *Daemon) func() {
	var offset atomic.Int64
	start := time.Now()
	d.secretNow = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	return func() { offset.Add(int64(secretRevalidateWindow)) }
}

func TestAccessGuardServesSecretsFromMemory(t *testing.T) {
	for _, c := range secretCases() {
		t.Run(c.name, func(t *testing.T) {
			d := authFixture(t)
			d.lan = true
			advance := useSecretClock(d)
			path := filepath.Join(d.dir, c.file)
			cred := c.cred(t, d)
			backdateSecret(t, path, time.Hour)
			const requests = 12
			checkWindow := func(wantStats int64) {
				t.Helper()
				reads, stats := secretCacheIO()
				for i := range requests {
					if code := guardCode(d, c.req(cred)); code != http.StatusNoContent {
						t.Fatalf("request %d = %d, want 204", i, code)
					}
				}
				gotReads, gotStats := secretCacheIO()
				if gotStats-stats != wantStats || gotReads-reads > wantStats {
					t.Fatalf("window I/O: reads=%d stats=%d, want <=%d reads and %d stats", gotReads-reads, gotStats-stats, wantStats, wantStats)
				}
			}
			checkWindow(0) // The local mint already populated daemon RAM.
			advance()
			checkWindow(1)
			checkWindow(0)

			const fresh = "externally-replaced-secret"
			if err := writePrivateFile(d.dir, c.file, []byte(fresh+"\n")); err != nil {
				t.Fatal(err)
			}
			checkWindow(0) // An external writer cannot bypass the bounded window.
			advance()
			if code := guardCode(d, c.req(cred)); code == http.StatusNoContent {
				t.Fatal("external replacement was not observed within one window")
			}
			cred = c.cred(t, d)
			checkWindow(0)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			checkWindow(0)
			advance()
			if code := guardCode(d, c.req(cred)); code == http.StatusNoContent {
				t.Fatal("external deletion was not observed within one window")
			}
			if again := c.cred(t, d); again == cred {
				t.Fatal("deletion kept the credential")
			} else {
				cred = again
			}
			checkWindow(0)
		})
	}
}

// TestAccessGuardRefusesAnUnreadableSecret: a secret file that stats but
// cannot be read refuses every request, even one whose credential the cache
// accepted a moment before, and is never replaced by a new mint.
func TestAccessGuardRefusesAnUnreadableSecret(t *testing.T) {
	for _, c := range secretCases() {
		t.Run(c.name, func(t *testing.T) {
			d := authFixture(t)
			d.lan = true
			advance := useSecretClock(d)
			path := filepath.Join(d.dir, c.file)
			cred := c.cred(t, d)
			backdateSecret(t, path, time.Hour)
			if code := guardCode(d, c.req(cred)); code != http.StatusNoContent {
				t.Fatalf("cached credential = %d, want 204", code)
			}

			// A directory in the file's place stats but cannot be read.
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
			advance()
			// The error refuses before any mint: no replacement is
			// attempted, not merely one that fails on the directory.
			replaces := wsstate.FileIOCounters()["file_io_atomic_replace"]
			for i := 0; i < 2; i++ {
				if code := guardCode(d, c.req(cred)); code != c.refused {
					t.Fatalf("request %d with an unreadable secret = %d, want %d", i, code, c.refused)
				}
			}
			if n := wsstate.FileIOCounters()["file_io_atomic_replace"] - replaces; n != 0 {
				t.Fatalf("an unreadable secret attempted %d replacements, want none", n)
			}
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				t.Fatalf("the unreadable secret was replaced: %v", err)
			}
		})
	}
}

// TestPersistedSecretConcurrentFirstUseMintsOnce: requests racing the first
// mint agree on one secret, since the miss path rereads under tokenMu.
func TestPersistedSecretConcurrentFirstUseMintsOnce(t *testing.T) {
	d := authFixture(t)
	before := wsstate.FileIOCounters()["file_io_atomic_replace"]
	const callers = 8
	got := make([]string, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			got[i], _, errs[i] = d.persistedSecret(LANTokenFileName)
		}(i)
	}
	wg.Wait()
	if n := wsstate.FileIOCounters()["file_io_atomic_replace"] - before; n != 1 {
		t.Fatalf("concurrent first requests minted %d times, want 1", n)
	}
	for i := range got {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if got[i] == "" || got[i] != got[0] {
			t.Fatalf("caller %d got a different secret than caller 0", i)
		}
	}
}

func TestPersistedSecretSharingViolationRecoveryAndAccessDeniedFastFail(t *testing.T) {
	errSharing := errors.New("simulated ERROR_SHARING_VIOLATION")

	t.Run("same_daemon_publish_race_serves_published_secret_immediately", func(t *testing.T) {
		d := authFixture(t)
		d.lan = true
		minted, ok, err := d.persistedSecret(LANTokenFileName)
		if err != nil || !ok || minted == "" {
			t.Fatalf("initial persistedSecret = (%q, %v, %v)", minted, ok, err)
		}

		var reads atomic.Int32
		d.secretSharing = func(err error) bool { return errors.Is(err, errSharing) }
		d.secretRead = func(string) ([]byte, error) {
			reads.Add(1)
			return nil, errSharing
		}
		d.secretRetryWait = 250 * time.Millisecond
		useSecretClock(d)()

		start := time.Now()
		got, mintedAgain, err := d.persistedSecret(LANTokenFileName)
		elapsed := time.Since(start)
		if err != nil || mintedAgain || got != minted {
			t.Fatalf("persistedSecret under publish race = (%q, %v, %v), want (%q, false, nil)", got, mintedAgain, err, minted)
		}
		if reads.Load() != 1 {
			t.Fatalf("same-daemon publish race read attempts = %d, want 1 (fast path without sleeping)", reads.Load())
		}
		if elapsed > 100*time.Millisecond {
			t.Fatalf("same-daemon publish race took %v, want immediate fast path", elapsed)
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "198.51.100.10:12345"
		req.Header.Set("Cookie", lanTokenCookie+"="+minted)
		if code := guardCode(d, req); code != http.StatusNoContent {
			t.Fatalf("accessGuard under publish race = %d, want 204", code)
		}
	})

	t.Run("external_rotation_under_sharing_violation_observes_new_secret", func(t *testing.T) {
		d := authFixture(t)
		minted, _, err := d.persistedSecret(LANTokenFileName)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(d.dir, LANTokenFileName)
		backdateSecret(t, path, time.Hour)
		const rotated = "externally-rotated-secret-value"
		if err := writePrivateFile(d.dir, LANTokenFileName, []byte(rotated+"\n")); err != nil {
			t.Fatal(err)
		}

		var reads atomic.Int32
		d.secretSharing = func(err error) bool { return errors.Is(err, errSharing) }
		d.secretRead = func(p string) ([]byte, error) {
			if reads.Add(1) <= 2 {
				return nil, errSharing
			}
			return wsstate.ReadFileCached(p)
		}
		d.secretRetryWait = 300 * time.Millisecond
		useSecretClock(d)()

		got, mintedAgain, err := d.persistedSecret(LANTokenFileName)
		if err != nil || mintedAgain || got != rotated {
			t.Fatalf("persistedSecret after external rotation = (%q, %v, %v), want (%q, false, nil) (old=%q)", got, mintedAgain, err, rotated, minted)
		}
		if reads.Load() < 3 {
			t.Fatalf("expected retry loop after metadata changed, got %d reads", reads.Load())
		}
	})

	t.Run("access_denied_fails_fast_without_retry", func(t *testing.T) {
		d := authFixture(t)
		d.lan = true
		minted, _, err := d.persistedSecret(LANTokenFileName)
		if err != nil {
			t.Fatal(err)
		}
		var reads atomic.Int32
		d.secretSharing = func(err error) bool { return errors.Is(err, errSharing) }
		d.secretRead = func(string) ([]byte, error) {
			reads.Add(1)
			return nil, fs.ErrPermission
		}
		d.secretRetryWait = 500 * time.Millisecond
		useSecretClock(d)()

		start := time.Now()
		_, _, err = d.persistedSecret(LANTokenFileName)
		elapsed := time.Since(start)
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("err = %v, want fs.ErrPermission", err)
		}
		if reads.Load() != 1 {
			t.Fatalf("permission error attempted %d reads, want 1 (fast fail)", reads.Load())
		}
		if elapsed > 100*time.Millisecond {
			t.Fatalf("permission error took %v, want fast fail", elapsed)
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "198.51.100.10:12345"
		req.Header.Set("Cookie", lanTokenCookie+"="+minted)
		if code := guardCode(d, req); code != http.StatusServiceUnavailable {
			t.Fatalf("accessGuard on permission error = %d, want 503", code)
		}
	})
}

func TestPersistedSecretMintRechecksAWindowMiss(t *testing.T) {
	d := authFixture(t)
	if got, err := d.readSecretState(LANTokenFileName, false); got != "" || err != nil {
		t.Fatalf("initial miss = %q %v", got, err)
	}
	const external = "published-after-window-miss"
	if err := writePrivateFile(d.dir, LANTokenFileName, []byte(external)); err != nil {
		t.Fatal(err)
	}
	got, minted, err := d.persistedSecret(LANTokenFileName)
	if err != nil || minted || got != external {
		t.Fatalf("mint recheck = %q %v %v", got, minted, err)
	}
}
