package wssecret

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// resetWarningForTest clears the log-once state and writer.
func resetWarningForTest() {
	warnState.mu.Lock()
	warnState.logged = false
	warnState.w = nil
	warnState.mu.Unlock()
}

func saltOnlyForWarning() Protector {
	return MachineProtector(ProtectorMachineID, func() string { return "" })
}

func TestWarningDegradedLoggedOncePerProcess(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var buf lockedBuf
	defer SetWarningWriter(&buf)()

	k, _ := OpenWithProtector(authDir, saltOnlyForWarning())
	if buf.String() != "" {
		t.Fatalf("absent keyring logged: %q", buf.String())
	}
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if got != k.Warning()+"\n" {
		t.Fatalf("mint log = %q", got)
	}
	if strings.Contains(got, k.KeyID()) {
		t.Fatal("warning leaks key id")
	}
	if _, err := OpenWithProtector(authDir, smokeProtector()); err != nil {
		t.Fatal(err)
	}
	if _, err := k.Sealer(PurposeCredentials); err != nil {
		t.Fatal(err)
	}
	if buf.String() != got {
		t.Fatalf("warning repeated: %q", buf.String())
	}
}

func TestWarningDegradedLoadLogged(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var sink lockedBuf
	restoreMint := SetWarningWriter(&sink)
	k, _ := OpenWithProtector(authDir, saltOnlyForWarning())
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	restoreMint()
	resetWarningForTest() // a fresh process loading the existing file
	var buf lockedBuf
	restore := SetWarningWriter(&buf)
	if _, err := OpenWithProtector(authDir, smokeProtector()); err != nil {
		t.Fatal(err)
	}
	restore()
	if !strings.Contains(buf.String(), "reduced-protection") {
		t.Fatalf("load log = %q", buf.String())
	}
}

func TestWarningHealthySilentAndConcurrentOnce(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	resetWarningForTest()
	t.Cleanup(resetWarningForTest)
	var buf lockedBuf
	defer SetWarningWriter(&buf)()

	hk, _ := OpenWithProtector(t.TempDir(), smokeProtector())
	if err := hk.Ensure(); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "" {
		t.Fatalf("healthy keyring logged: %q", buf.String())
	}

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k, _ := OpenWithProtector(authDir, saltOnlyForWarning())
			_ = k.Ensure()
			_, _ = k.Sealer(PurposeCredentials)
		}()
	}
	wg.Wait()
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Fatalf("warning lines = %d, want 1: %q", n, buf.String())
	}
}

func TestWarningSealerUnsupportedVersionOmitsByte(t *testing.T) {
	authDir, _ := fixtureDirs(t)
	k, _ := OpenWithProtector(authDir, smokeProtector())
	if err := k.Ensure(); err != nil {
		t.Fatal(err)
	}
	s, err := k.Sealer(PurposeCredentials)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Open([]byte{0xAB, 1, 2, 3}, nil)
	if err == nil || strings.Contains(strings.ToLower(err.Error()), "0xab") {
		t.Fatalf("error = %v", err)
	}
}
