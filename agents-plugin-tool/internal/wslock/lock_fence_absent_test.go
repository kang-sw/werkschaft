package wslock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
)

// The explicit absent-attempt return is the only fence error that may carry
// the positive ErrAttemptNotFound marker, and it must keep matching
// os.ErrNotExist with the historical text for existing callers.
func TestFenceAbsentAttemptCarriesPositiveMarker(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	id := uuid.NewString()
	err := l.Fence(testContext(t), id)
	if err == nil {
		t.Fatal("absent fence accepted")
	}
	if !errors.Is(err, ErrAttemptNotFound) {
		t.Fatalf("absent fence err=%v, want ErrAttemptNotFound marker", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent fence err=%v, want os.ErrNotExist preserved", err)
	}
	if want := fmt.Sprintf("wslock: attempt %s: %s", id, os.ErrNotExist); err.Error() != want {
		t.Fatalf("absent fence text=%q, want %q", err.Error(), want)
	}
}

// A listed but unreadable (malformed) attempt is not absent: neither the
// marker nor os.ErrNotExist may be reported for it.
func TestFenceMalformedAttemptIsNotAbsentMarker(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	e := entry{boot: l.boot, ticket: 1, id: uuid.NewString(), generation: 1, phase: "waiting"}
	if err := os.WriteFile(filepath.Join(l.dir, e.filename()), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	err := l.Fence(testContext(t), e.id)
	if err == nil {
		t.Fatal("malformed fence accepted")
	}
	if errors.Is(err, ErrAttemptNotFound) || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("malformed fence err=%v, must not present as absent", err)
	}
}

// Generic and joined ENOENT values are not the positive marker: a raced
// record load or a domain probe joined with ErrDomainNotEmpty must never be
// mistaken for the explicit absent-attempt proof.
func TestFenceGenericENOENTIsNotAbsentMarker(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"generic", fmt.Errorf("open record: %w", os.ErrNotExist)},
		{"joinedDomainNotEmpty", errors.Join(ErrDomainNotEmpty, os.ErrNotExist)},
		{"joinedGeneric", errors.Join(errors.New("probe"), fmt.Errorf("stat: %w", os.ErrNotExist))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !errors.Is(tc.err, os.ErrNotExist) {
				t.Fatalf("fixture err=%v, want os.ErrNotExist", tc.err)
			}
			if errors.Is(tc.err, ErrAttemptNotFound) {
				t.Fatalf("generic ENOENT err=%v carried the absent marker", tc.err)
			}
		})
	}
}
