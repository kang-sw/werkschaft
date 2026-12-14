package wsauditstore

import (
	"context"
	"testing"
)

// stressScale sizes one byte-pressure fixture. The heavy-tagged tests keep
// their original names and run at full scale (div 1, the production-clamped
// caps). Their default-lane twins divide every byte cap and payload by div,
// so they cross the same per-session, store-total, RAW, segment and body
// bounds while wsredact scans a fraction of the bytes on every append.
type stressScale struct {
	div int64
}

var (
	fullStress = stressScale{div: 1}
	fastStress = stressScale{div: 4}
)

// full reports whether the fixture runs at its original heavy scale.
func (sc stressScale) full() bool { return sc.div == 1 }

// count picks a fixture's repetition count: the original at full scale,
// fast for the default-lane twin.
func (sc stressScale) count(full, fast int) int {
	if sc.full() {
		return full
	}
	return fast
}

// n scales a byte count.
func (sc stressScale) n(bytes int64) int64 { return bytes / sc.div }

// lim scales a limit set's byte caps; retention stays as written. A scaled
// RAW cap still holds one segment, as Validate requires of every RAW cap.
func (sc stressScale) lim(l Limits) Limits {
	if sc.full() {
		return l
	}
	l.SessionBytes /= sc.div
	l.TotalBytes /= sc.div
	l.BodyBytes /= sc.div
	if l.RawBytes != 0 {
		l.RawBytes = max(l.RawBytes/sc.div, l.SegmentBytes())
	}
	return l
}

// open is openTest at full scale, so the heavy fixtures and every unscaled
// caller keep Open's production clamping. A scaled fixture opens with
// exactly the limits mutate sets, see openUnclamped.
func (sc stressScale) open(t *testing.T, root string, mutate func(*Options)) (*Store, *syncBuffer) {
	t.Helper()
	if sc.full() {
		return openTest(t, root, mutate)
	}
	return openUnclamped(t, root, mutate)
}

// openUnclamped is openTest for limits below Open's clamp floors (4 MiB caps,
// 4 KiB bodies). Open runs with the clamped set; the inventory scan is held
// at the existing scanBefore seam until the writer has installed the exact
// requested limits, so Open-time cap enforcement, deferred retention and
// every later write already see them. A limit set Clamp keeps opens exactly
// like openTest.
func openUnclamped(t *testing.T, root string, mutate func(*Options)) (*Store, *syncBuffer) {
	t.Helper()
	log := &syncBuffer{}
	opts := Options{Root: root, Log: log, SweepInterval: -1}
	if mutate != nil {
		mutate(&opts)
	}
	want := opts.Limits
	clamped, _ := want.Clamp()
	if want == (Limits{}) || clamped == want {
		s, err := Open(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.WaitInventory(context.Background()); err != nil {
			t.Fatal(err)
		}
		return s, log
	}
	opts.Limits = clamped
	release := make(chan struct{})
	released := false
	next := opts.scanBefore
	opts.scanBefore = func(ctx context.Context, dir string) error {
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		if next != nil {
			return next(ctx, dir)
		}
		return nil
	}
	s, err := Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !released {
			close(release)
		}
		_ = s.Close()
	})
	windowWriter(t, s, func() error { s.limits = want; return nil })
	close(release)
	released = true
	if err := s.WaitInventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s, log
}
