//go:build linux

package wslock

import (
	"context"
	"errors"
	"testing"
)

func TestLinuxProofClassification(t *testing.T) {
	for _, tc := range []struct {
		name       string
		dead, seen bool
		cause      error
		typed      bool
	}{
		{"churn", true, false, errUnstableSnapshot, true},
		{"member", true, true, errUnstableSnapshot, false},
		{"unknown", false, false, errUnstableSnapshot, false},
		{"permission", true, false, ErrAccessDenied, false},
		{"identity", true, false, errIdentityMismatch, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &linuxDomain{dead: tc.dead, pidfd: -1}
			d.scan = func(_ context.Context, w *unixProofWindow) ([]unixProcMember, error) {
				w.attempts = 3
				w.memberSeen = tc.seen
				return nil, tc.cause
			}
			err := d.Fence(context.Background())
			var churn *ProofChurnError
			if errors.As(err, &churn) != tc.typed || !errors.Is(err, tc.cause) {
				t.Fatalf("err=%v", err)
			}
			if churn != nil && churn.Attempts != 3 {
				t.Fatal(churn)
			}
		})
	}
}

func TestLinuxEmptyProofReuse(t *testing.T) {
	for _, fence := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "fence"}[fence], func(t *testing.T) {
			d := &linuxDomain{dead: true, pidfd: -1}
			calls := 0
			d.scan = func(context.Context, *unixProofWindow) ([]unixProcMember, error) { calls++; return nil, nil }
			if fence {
				if err := d.Fence(context.Background()); err != nil {
					t.Fatal(err)
				}
			} else {
				if ok, err := d.Empty(); err != nil || !ok {
					t.Fatalf("empty=%v err=%v", ok, err)
				}
			}
			d.scan = func(context.Context, *unixProofWindow) ([]unixProcMember, error) {
				t.Fatal("rescanned permanent proof")
				return nil, errUnstableSnapshot
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if ok, err := d.emptyContext(ctx); err != nil || !ok || calls != 1 {
				t.Fatalf("empty=%v err=%v calls=%d", ok, err, calls)
			}
		})
	}
}

func TestLinuxUnprovenEmptyHonorsCancellation(t *testing.T) {
	d := &linuxDomain{dead: true, pidfd: -1}
	d.scan = func(context.Context, *unixProofWindow) ([]unixProcMember, error) {
		t.Fatal("scanned cancelled check")
		return nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lease := &Lease{domain: d}
	if err := lease.ReleaseContext(ctx); !errors.Is(err, context.Canceled) || !errors.Is(err, ErrDomainNotEmpty) {
		t.Fatal(err)
	}
}

func TestLinuxLeaseReleaseReusesFenceProof(t *testing.T) {
	s := startSupervisor(t)
	l := testLock(t, t.TempDir(), Options{})
	lease, err := l.Acquire(testContext(t), s.domain)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.domain.Fence(testContext(t)); err != nil {
		t.Fatal(err)
	}
	d := s.domain.(*linuxDomain)
	original := d.scan
	defer func() { d.scan = original }()
	d.scan = func(context.Context, *unixProofWindow) ([]unixProcMember, error) {
		t.Fatal("lease release rescanned fenced domain")
		return nil, errUnstableSnapshot
	}
	if err := lease.ReleaseContext(testContext(t)); err != nil {
		t.Fatal(err)
	}
}
