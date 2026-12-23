package wsproctree

import (
	"context"
	"os"
	"testing"
)

// Safety guard for this package's own tests: the default backend is an
// empty synthetic table, so Census/ForceStop under `go test` here can
// never touch the real process table. Downstream packages' tests do not
// run this init; they are protected by the go-test-binary guard in
// resolveCutoverBackend and must additionally install their own fake
// backend with InstallCutoverBackend. The fuller synthetic suites live
// in a separate test leaf.

type cutoverGuardEmptyBackend struct{}

func (cutoverGuardEmptyBackend) List(ctx context.Context) ([]ProcInfo, error) {
	return nil, nil
}

func (cutoverGuardEmptyBackend) Inspect(ctx context.Context, pid int) (ProcInfo, bool, error) {
	return ProcInfo{}, false, nil
}

func (cutoverGuardEmptyBackend) CurrentUser(ctx context.Context) (string, error) {
	return "uid:0", nil
}

func (cutoverGuardEmptyBackend) SelfPID() int { return os.Getpid() }

func (cutoverGuardEmptyBackend) Terminate(ctx context.Context, p ProcInfo, force bool) error {
	return nil
}

func init() {
	installCutoverBackend(cutoverGuardEmptyBackend{})
}

func TestCutoverGuardDefaultSyntheticEmpty(t *testing.T) {
	got, err := Census(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("Census with synthetic guard backend: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Census with synthetic guard backend = %v, want empty", got)
	}
}

func TestCutoverGuardGoTestBinaryDetected(t *testing.T) {
	if !looksLikeGoTestBinary() {
		t.Fatal("go test binary was not detected; the production guard would hand tests the real process table")
	}
}
