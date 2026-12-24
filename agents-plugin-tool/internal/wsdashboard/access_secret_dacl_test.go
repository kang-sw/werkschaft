package wsdashboard

import (
	"bytes"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestWritePrivateFileRestrictErrorCleansUpTempAndWrapsError(t *testing.T) {
	t.Run("new_target", func(t *testing.T) {
		dir := t.TempDir()
		sentinel := errors.New("simulated restrict failure")
		var restrictCalls int
		restrict := func(p string) error {
			restrictCalls++
			st, err := os.Stat(p)
			if err != nil {
				t.Fatalf("stat temp file %s before write: %v", p, err)
			}
			if st.Size() != 0 {
				t.Fatalf("temp file size before restrict = %d, want 0", st.Size())
			}
			return sentinel
		}

		err := writePrivateFileWithRestrict(dir, endpointFileName, []byte("secret-payload"), restrict)
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want errors.Is(sentinel)", err)
		}
		if !strings.Contains(err.Error(), "restrict") || !strings.Contains(err.Error(), endpointFileName) {
			t.Fatalf("err = %q, want it to mention both %q and %q", err.Error(), "restrict", endpointFileName)
		}
		if restrictCalls != 1 {
			t.Fatalf("restrict calls = %d, want 1", restrictCalls)
		}
		if _, statErr := os.Stat(filepath.Join(dir, endpointFileName)); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("target stat err = %v, want fs.ErrNotExist", statErr)
		}
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			t.Fatalf("ReadDir(%s): %v", dir, readErr)
		}
		if len(entries) != 0 {
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			t.Fatalf("dir entries after restrict error = %v, want empty", names)
		}
	})

	t.Run("existing_target_preserved", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, endpointFileName)
		const original = "original"
		if err := os.WriteFile(target, []byte(original), 0o600); err != nil {
			t.Fatal(err)
		}

		sentinel := errors.New("simulated restrict failure")
		err := writePrivateFileWithRestrict(dir, endpointFileName, []byte("replacement"), func(p string) error {
			st, statErr := os.Stat(p)
			if statErr != nil {
				t.Fatalf("stat temp file %s before write: %v", p, statErr)
			}
			if st.Size() != 0 {
				t.Fatalf("temp file size before restrict = %d, want 0", st.Size())
			}
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("err = %v, want errors.Is(sentinel)", err)
		}
		if !strings.Contains(err.Error(), "restrict") || !strings.Contains(err.Error(), endpointFileName) {
			t.Fatalf("err = %q, want it to mention both %q and %q", err.Error(), "restrict", endpointFileName)
		}

		got, readErr := os.ReadFile(target)
		if readErr != nil {
			t.Fatalf("ReadFile(%s): %v", target, readErr)
		}
		if string(got) != original {
			t.Fatalf("target content = %q, want %q", string(got), original)
		}
		entries, dirErr := os.ReadDir(dir)
		if dirErr != nil {
			t.Fatalf("ReadDir(%s): %v", dir, dirErr)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Fatalf("leftover temp file %q remained in %s", e.Name(), dir)
			}
		}
	})

	t.Run("success_pre_write_order", func(t *testing.T) {
		dir := t.TempDir()
		const payload = "secret-payload"
		var restrictCalls int
		err := writePrivateFileWithRestrict(dir, endpointFileName, []byte(payload), func(p string) error {
			restrictCalls++
			st, statErr := os.Stat(p)
			if statErr != nil {
				t.Fatalf("stat temp file %s before write: %v", p, statErr)
			}
			if st.Size() != 0 {
				t.Fatalf("temp file size before restrict = %d, want 0", st.Size())
			}
			return wscred.RestrictPrivateFile(p)
		})
		if err != nil {
			t.Fatalf("writePrivateFileWithRestrict: %v", err)
		}
		if restrictCalls != 1 {
			t.Fatalf("restrict calls = %d, want 1", restrictCalls)
		}

		target := filepath.Join(dir, endpointFileName)
		got, readErr := os.ReadFile(target)
		if readErr != nil {
			t.Fatalf("ReadFile(%s): %v", target, readErr)
		}
		if string(got) != payload {
			t.Fatalf("target content = %q, want %q", string(got), payload)
		}
		entries, dirErr := os.ReadDir(dir)
		if dirErr != nil {
			t.Fatalf("ReadDir(%s): %v", dir, dirErr)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Fatalf("leftover temp file %q remained in %s", e.Name(), dir)
			}
		}
		if runtime.GOOS != "windows" {
			st, statErr := os.Stat(target)
			if statErr != nil {
				t.Fatalf("Stat(%s): %v", target, statErr)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("target permissions = %o, want 0600", st.Mode().Perm())
			}
		}
	})
}

func TestReadSecretStateTightensOncePerDaemonAndSurvivesFailure(t *testing.T) {
	writeSecretFile := func(t *testing.T, path, secret string, perm os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(secret+"\n"), perm); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" {
			if err := os.Chmod(path, perm); err != nil {
				t.Fatal(err)
			}
		}
		backdateSecret(t, path, time.Hour)
	}

	t.Run("persistedSecret_tightens_once_across_revalidations", func(t *testing.T) {
		d := authFixture(t)
		const secret = "legacy-localhost-secret"
		path := filepath.Join(d.dir, localhostSecretFile)
		writeSecretFile(t, path, secret, 0o644)

		var calls int
		d.secretRestrict = func(p string) error {
			calls++
			return wscred.RestrictPrivateFile(p)
		}
		advance := useSecretClock(d)

		got, minted, err := d.persistedSecret(localhostSecretFile)
		if err != nil || minted || got != secret {
			t.Fatalf("initial persistedSecret = (%q, %v, %v), want (%q, false, nil)", got, minted, err, secret)
		}
		if calls != 1 {
			t.Fatalf("restrict calls after initial load = %d, want 1", calls)
		}

		for i := range 3 {
			advance()
			got, minted, err = d.persistedSecret(localhostSecretFile)
			if err != nil || minted || got != secret {
				t.Fatalf("revalidation %d persistedSecret = (%q, %v, %v), want (%q, false, nil)", i+1, got, minted, err, secret)
			}
		}
		if calls != 1 {
			t.Fatalf("restrict calls after revalidations = %d, want 1", calls)
		}
		if runtime.GOOS != "windows" {
			st, statErr := os.Stat(path)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("permissions = %o, want 0600", st.Mode().Perm())
			}
		}
	})

	t.Run("loopback_readSecret_tightens_once_across_revalidations", func(t *testing.T) {
		d := authFixture(t)
		d.lan = false
		const secret = "legacy-lan-token"
		path := filepath.Join(d.dir, LANTokenFileName)
		writeSecretFile(t, path, secret, 0o644)

		var calls int
		d.secretRestrict = func(p string) error {
			calls++
			return wscred.RestrictPrivateFile(p)
		}
		advance := useSecretClock(d)

		got, err := d.readSecret(LANTokenFileName)
		if err != nil || got != secret {
			t.Fatalf("initial readSecret = (%q, %v), want (%q, nil)", got, err, secret)
		}
		if calls != 1 {
			t.Fatalf("restrict calls after initial load = %d, want 1", calls)
		}

		for i := range 3 {
			advance()
			got, err = d.readSecret(LANTokenFileName)
			if err != nil || got != secret {
				t.Fatalf("revalidation %d readSecret = (%q, %v), want (%q, nil)", i+1, got, err, secret)
			}
		}
		if calls != 1 {
			t.Fatalf("restrict calls after revalidations = %d, want 1", calls)
		}
		if runtime.GOOS != "windows" {
			st, statErr := os.Stat(path)
			if statErr != nil {
				t.Fatal(statErr)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("permissions = %o, want 0600", st.Mode().Perm())
			}
		}
	})

	t.Run("tighten_error_marked_on_attempt_logs_warning_and_keeps_auth_working", func(t *testing.T) {
		d := authFixture(t)
		d.lan = true
		var logBuf bytes.Buffer
		d.log = &logBuf

		const localSecret = "preexisting-localhost-secret"
		const lanSecret = "preexisting-lan-token"
		writeSecretFile(t, filepath.Join(d.dir, localhostSecretFile), localSecret, 0o644)
		writeSecretFile(t, filepath.Join(d.dir, LANTokenFileName), lanSecret, 0o644)

		errWriteDAC := errors.New("simulated WRITE_DAC access denied")
		calls := map[string]int{}
		d.secretRestrict = func(p string) error {
			calls[filepath.Base(p)]++
			return errWriteDAC
		}
		advance := useSecretClock(d)

		localCookie, err := d.localhostCookieValue()
		if err != nil || localCookie == "" {
			t.Fatalf("localhostCookieValue = (%q, %v)", localCookie, err)
		}
		lanTok, err := d.lanToken()
		if err != nil || lanTok != lanSecret {
			t.Fatalf("lanToken = (%q, %v), want (%q, nil)", lanTok, err, lanSecret)
		}

		checkWindow := func(window int) {
			t.Helper()
			gotCookie, cookieErr := d.localhostCookieValue()
			if cookieErr != nil || gotCookie != localCookie {
				t.Fatalf("window %d localhostCookieValue = (%q, %v), want (%q, nil)", window, gotCookie, cookieErr, localCookie)
			}
			gotLAN, lanErr := d.lanToken()
			if lanErr != nil || gotLAN != lanSecret {
				t.Fatalf("window %d lanToken = (%q, %v), want (%q, nil)", window, gotLAN, lanErr, lanSecret)
			}

			localReq := authRequest(http.MethodGet, "/future-route", "")
			localReq.AddCookie(&http.Cookie{Name: localhostCookieName, Value: gotCookie})
			if code := guardCode(d, localReq); code != http.StatusNoContent {
				t.Fatalf("window %d localhost guardCode = %d, want 204", window, code)
			}

			lanReq := httptest.NewRequest(http.MethodGet, "/future-route", nil)
			lanReq.RemoteAddr = "192.168.7.30:50000"
			lanReq.Host = "192.168.7.20:43210"
			lanReq.AddCookie(&http.Cookie{Name: lanTokenCookie, Value: gotLAN})
			if code := guardCode(d, lanReq); code != http.StatusNoContent {
				t.Fatalf("window %d LAN guardCode = %d, want 204", window, code)
			}
		}

		checkWindow(0)
		for i := 1; i <= 3; i++ {
			advance()
			checkWindow(i)
		}

		if calls[localhostSecretFile] != 1 {
			t.Fatalf("restrict calls for %s = %d, want 1", localhostSecretFile, calls[localhostSecretFile])
		}
		if calls[LANTokenFileName] != 1 {
			t.Fatalf("restrict calls for %s = %d, want 1", LANTokenFileName, calls[LANTokenFileName])
		}

		logOut := logBuf.String()
		if got := strings.Count(logOut, localhostSecretFile); got != 1 {
			t.Fatalf("log count for %s = %d, want 1; log:\n%s", localhostSecretFile, got, logOut)
		}
		if got := strings.Count(logOut, LANTokenFileName); got != 1 {
			t.Fatalf("log count for %s = %d, want 1; log:\n%s", LANTokenFileName, got, logOut)
		}
		if got := strings.Count(logOut, errWriteDAC.Error()); got != 2 {
			t.Fatalf("log count for %q = %d, want 2; log:\n%s", errWriteDAC.Error(), got, logOut)
		}
		for _, name := range []string{localhostSecretFile, LANTokenFileName} {
			matched := false
			for _, line := range strings.Split(strings.TrimSpace(logOut), "\n") {
				if strings.Contains(line, name) && strings.Contains(line, errWriteDAC.Error()) {
					matched = true
					break
				}
			}
			if !matched {
				t.Fatalf("log missing warning line with both %q and %q; log:\n%s", name, errWriteDAC.Error(), logOut)
			}
		}
	})

	t.Run("minted_secret_skips_redundant_load_tightening", func(t *testing.T) {
		d := authFixture(t)
		var calls int
		d.secretRestrict = func(p string) error {
			calls++
			return wscred.RestrictPrivateFile(p)
		}
		advance := useSecretClock(d)

		mintedSecret, minted, err := d.persistedSecret(LANTokenFileName)
		if err != nil || !minted || mintedSecret == "" {
			t.Fatalf("initial persistedSecret = (%q, %v, %v), want non-empty minted secret", mintedSecret, minted, err)
		}
		for i := range 2 {
			advance()
			got, mintedAgain, err := d.persistedSecret(LANTokenFileName)
			if err != nil || mintedAgain || got != mintedSecret {
				t.Fatalf("revalidation %d persistedSecret = (%q, %v, %v), want (%q, false, nil)", i+1, got, mintedAgain, err, mintedSecret)
			}
		}
		if calls != 0 {
			t.Fatalf("restrict calls after mint and revalidations = %d, want 0", calls)
		}
	})

	t.Run("missing_secret_does_not_consume_tighten_guard", func(t *testing.T) {
		d := authFixture(t)
		var calls int
		d.secretRestrict = func(p string) error {
			calls++
			return wscred.RestrictPrivateFile(p)
		}

		got, err := d.readSecret(LANTokenFileName)
		if err != nil || got != "" {
			t.Fatalf("missing readSecret = (%q, %v), want (\"\", nil)", got, err)
		}
		if calls != 0 {
			t.Fatalf("restrict calls on missing secret = %d, want 0", calls)
		}

		const external = "externally-written-lan-token"
		if err := os.WriteFile(filepath.Join(d.dir, LANTokenFileName), []byte(external+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, minted, err := d.persistedSecret(LANTokenFileName)
		if err != nil || minted || got != external {
			t.Fatalf("persistedSecret after external write = (%q, %v, %v), want (%q, false, nil)", got, minted, err, external)
		}
		if calls != 1 {
			t.Fatalf("restrict calls after loading external secret = %d, want 1", calls)
		}
	})

	t.Run("unreadable_secret_does_not_consume_tighten_guard", func(t *testing.T) {
		d := authFixture(t)
		const secret = "readable-after-permission-restored"
		path := filepath.Join(d.dir, LANTokenFileName)
		writeSecretFile(t, path, secret, 0o644)

		var calls int
		d.secretRestrict = func(p string) error {
			calls++
			return wscred.RestrictPrivateFile(p)
		}
		d.secretRead = func(string) ([]byte, error) {
			return nil, fs.ErrPermission
		}
		advance := useSecretClock(d)

		got, err := d.readSecret(LANTokenFileName)
		if !errors.Is(err, fs.ErrPermission) || got != "" {
			t.Fatalf("unreadable readSecret = (%q, %v), want (\"\", fs.ErrPermission)", got, err)
		}
		if calls != 0 {
			t.Fatalf("restrict calls on unreadable secret = %d, want 0", calls)
		}

		d.secretRead = wsstate.ReadFileCached
		advance()
		got, minted, err := d.persistedSecret(LANTokenFileName)
		if err != nil || minted || got != secret {
			t.Fatalf("persistedSecret after read restored = (%q, %v, %v), want (%q, false, nil)", got, minted, err, secret)
		}
		if calls != 1 {
			t.Fatalf("restrict calls after successful read = %d, want 1", calls)
		}
	})

	t.Run("concurrent_preexisting_load_tightens_once", func(t *testing.T) {
		d := authFixture(t)
		const secret = "concurrent-preexisting-lan-token"
		path := filepath.Join(d.dir, LANTokenFileName)
		writeSecretFile(t, path, secret, 0o644)

		var calls atomic.Int32
		d.secretRestrict = func(p string) error {
			calls.Add(1)
			return wscred.RestrictPrivateFile(p)
		}

		const callers = 8
		start := make(chan struct{})
		got := make([]string, callers)
		minted := make([]bool, callers)
		errs := make([]error, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				got[i], minted[i], errs[i] = d.persistedSecret(LANTokenFileName)
			}(i)
		}
		close(start)
		wg.Wait()

		for i := range callers {
			if errs[i] != nil || minted[i] || got[i] != secret {
				t.Fatalf("caller %d = (%q, %v, %v), want (%q, false, nil)", i, got[i], minted[i], errs[i], secret)
			}
		}
		if n := calls.Load(); n != 1 {
			t.Fatalf("concurrent pre-existing load restrict calls = %d, want 1", n)
		}
	})
}
