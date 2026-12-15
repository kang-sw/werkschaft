package wsagent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func archiveSupportFixture(t *testing.T, deferred bool) *Support {
	t.Helper()
	return NewSupport(SupportOptions{
		Runner: &Runner{opts: Options{Log: io.Discard}},
		Dir:    t.TempDir(), DeferLoad: deferred,
		Config: wsconfig.Options{ConfigHome: t.TempDir()},
	})
}

func checkArchiveSupport(t *testing.T, s *Support, known bool, want ...string) {
	t.Helper()
	got, ok := s.ArchiveSupportMembership([]string{"a", "b", "c", "absent", "a", ""})
	expected := map[string]bool{}
	for _, id := range want {
		expected[id] = true
	}
	if ok != known || (known && !reflect.DeepEqual(got, expected)) || (!known && len(got) != 0) {
		t.Fatalf("membership = %v, %v; want %v, %v", got, ok, expected, known)
	}
}

func TestArchiveSupportLegacyMembership(t *testing.T) {
	s := archiveSupportFixture(t, true)
	checkArchiveSupport(t, nil, false)
	checkArchiveSupport(t, s, false)
	s.LoadLegacy()
	checkArchiveSupport(t, s, true)
	for _, store := range []string{"one", "two"} {
		if err := s.setStoreMapping(store, "a"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.setStoreMapping("one", "b"); err != nil {
		t.Fatal(err)
	}
	checkArchiveSupport(t, s, true, "a", "b")
	if err := s.deleteStoreMapping("two"); err != nil {
		t.Fatal(err)
	}
	checkArchiveSupport(t, s, true, "b")
	if err := s.setStoreMapping("one", "b"); err != nil {
		t.Fatal(err)
	}
	s.LoadLegacy()
	checkArchiveSupport(t, s, true, "b")
	if err := os.WriteFile(s.path(), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	s.LoadLegacy()
	checkArchiveSupport(t, s, false)
	if err := os.Remove(s.path()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.path(), 0700); err != nil {
		t.Fatal(err)
	}
	s.LoadLegacy()
	checkArchiveSupport(t, s, false)
	if err := os.Remove(s.path()); err != nil {
		t.Fatal(err)
	}
	s.LoadLegacy()
	checkArchiveSupport(t, s, true)
	// A directory at the state-file path forces a portable atomic-write failure.
	if err := os.Mkdir(s.path(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.setStoreMapping("one", "c"); err == nil {
		t.Fatal("expected save failure")
	}
	checkArchiveSupport(t, s, false)
}

func TestArchiveSupportMetaMembership(t *testing.T) {
	s := archiveSupportFixture(t, true)
	store, err := wsmeta.Open(filepath.Join(t.TempDir(), "meta"), wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if _, err := store.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	snap := &wsmeta.Snapshot{}
	snap.Support.Stores = map[string]string{"one": "a", "two": "a", "three": "outside"}
	s.LoadFromMeta(store, snap)
	checkArchiveSupport(t, s, true, "a")
	if err := s.setStoreMapping("one", "b"); err != nil {
		t.Fatal(err)
	}
	checkArchiveSupport(t, s, true, "a", "b")
	if err := s.deleteStoreMapping("two"); err != nil {
		t.Fatal(err)
	}
	checkArchiveSupport(t, s, true, "b")
	snap.Support.Stores = map[string]string{"new": "c"}
	s.LoadFromMeta(store, snap)
	checkArchiveSupport(t, s, true, "c")
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.setStoreMapping("new", "a"); err == nil {
		t.Fatal("expected closed-store error")
	}
	if err := s.deleteStoreMapping("new"); err == nil {
		t.Fatal("expected closed-store error")
	}
	checkArchiveSupport(t, s, false)
	if s.supportRefs["c"] != 1 || s.supportRefs["a"] != 0 {
		t.Fatal("failed writes changed reverse index")
	}
	s.LoadFromMeta(store, nil)
	checkArchiveSupport(t, s, false)
	s.LoadFromMeta(nil, snap)
	checkArchiveSupport(t, s, false)
}
