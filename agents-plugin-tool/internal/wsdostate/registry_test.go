package wsdostate

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDoStateStores(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	r := NewDoStateStores(Options{})
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	if got := r.Existing(dir); got != nil {
		t.Fatal("Existing returned unopened store")
	}
	if _, err := os.Stat(filepath.Join(dir, DBName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Existing created database: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Existing created directory: %v", err)
	}
	first, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	equivalent := dir + string(filepath.Separator) + "." + string(filepath.Separator) + "child" + string(filepath.Separator) + ".."
	second, err := r.GetOrOpen(equivalent)
	if err != nil || second != first {
		t.Fatalf("equivalent = %p,%v; want %p", second, err, first)
	}
	relative, err := filepath.Rel(".", dir)
	if err == nil {
		same, err := r.GetOrOpen(relative)
		if err != nil || same != first {
			t.Fatalf("relative = %p,%v", same, err)
		}
	}
	if r.Existing(equivalent) != first {
		t.Fatal("Existing missed cached store")
	}
	other, err := r.GetOrOpen(filepath.Join(t.TempDir(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	if other == first {
		t.Fatal("distinct directories share store")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if r.Existing(dir) != nil {
		t.Fatal("closed registry exposes store")
	}
	if _, err := r.GetOrOpen(dir); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed registry: %v", err)
	}
	for _, s := range []*Store{first, other} {
		if _, err := s.Set(testCtx, ScopeLocal, "s", "k", "1", nil); !errors.Is(err, ErrClosed) {
			t.Fatalf("held store still open: %v", err)
		}
	}
	if len(r.stores) != 0 {
		t.Fatal("closed registry retained map")
	}
}

func TestRegistryClosedCachedStoreAndEmptyPath(t *testing.T) {
	r := NewDoStateStores(Options{})
	defer r.Close()
	if _, err := r.GetOrOpen(""); err == nil {
		t.Fatal("empty path accepted")
	}
	if r.Existing("") != nil {
		t.Fatal("empty path cached")
	}
	dir := t.TempDir()
	s, err := r.GetOrOpen(dir)
	if err != nil {
		t.Fatal(err)
	}
	rev := setTest(t, s, ScopeLocal, "s", "k", "1", nil)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if r.Existing(dir) != nil {
		t.Fatal("Existing exposed closed store")
	}
	reopened, err := r.GetOrOpen(dir)
	if err != nil || reopened == s {
		t.Fatalf("reopen = %p,%v", reopened, err)
	}
	assertValue(t, reopened, ScopeLocal, "s", "k", "1", rev)
}

func TestRegistryConcurrentGetOrOpen(t *testing.T) {
	r := NewDoStateStores(Options{})
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	dir := t.TempDir()
	const workers = 12
	start := make(chan struct{})
	done := make(chan struct{})
	stores := make(chan *Store, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s, err := r.GetOrOpen(dir)
			if err != nil {
				errs <- err
				return
			}
			stores <- s
		}()
	}
	go func() { wg.Wait(); close(done) }()
	close(start)
	wstestutil.WaitSignal(t, "registry opens complete", done)
	close(stores)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	var first *Store
	for s := range stores {
		if first == nil {
			first = s
		}
		if s != first {
			t.Fatal("concurrent opens produced multiple handles")
		}
	}
}
