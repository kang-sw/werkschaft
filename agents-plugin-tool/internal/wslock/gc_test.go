package wslock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicationAndReleaseOrdering(t *testing.T) {
	dir := t.TempDir()
	var l *Lock
	var d *fakeDomain
	var phases []string
	l = testLock(t, dir, Options{Event: func(event Event) {
		if strings.HasPrefix(event.Kind, "Published:") {
			names, err := os.ReadDir(dir)
			if err != nil {
				t.Error(err)
				return
			}
			phase := strings.TrimPrefix(event.Kind, "Published:")
			expected := 3
			if phase == "waiting" {
				expected = 2
			}
			if len(names) != expected {
				t.Errorf("G1 %s publication has %d entries, want %d including .tmp", phase, len(names), expected)
			}
			return
		}
		if event.Kind != "waiting" && event.Kind != "held" && event.Kind != "done" {
			return
		}
		phases = append(phases, event.Kind)
		names, err := os.ReadDir(dir)
		if err != nil {
			t.Error(err)
			return
		}
		records := 0
		for _, name := range names {
			if name.Name() == ".tmp" {
				continue
			}
			records++
			e, err := parseEntry(name.Name())
			if err != nil || e.phase != event.Kind {
				t.Errorf("boundary %s: %s, %v", event.Kind, name.Name(), err)
			}
		}
		if records != 1 {
			t.Errorf("boundary %s has %d records", event.Kind, records)
		}
		if event.Kind == "done" && !d.empty {
			t.Error("published done before empty proof")
		}
	}})
	d = newFake(l)
	a, err := l.Acquire(testContext(t), d)
	if err != nil {
		t.Fatal(err)
	}
	d.empty = true
	if err = a.Release(); err != nil {
		t.Fatal(err)
	}
	if len(phases) != 3 || phases[0] != "waiting" || phases[1] != "held" || phases[2] != "done" {
		t.Fatal(phases)
	}
	// G6: both long-lived directories survive release.
	if _, err = os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, ".tmp")); err != nil {
		t.Fatal(err)
	}
}

func TestCanceledAttemptDrainsBeforeWithdrawal(t *testing.T) {
	l := testLock(t, t.TempDir(), Options{})
	d := newFake(l)
	ctx := testContext(t)
	// Cancellation at the first published boundary exercises cancellation after
	// identity publication, with a live domain that must be fenced before G2.
	cancelCtx, cancel := context.WithCancel(ctx)
	l.options.Event = func(e Event) {
		if e.Kind == "waiting" {
			cancel()
		}
	}
	if _, err := l.Acquire(cancelCtx, d); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if !d.empty {
		t.Fatal("cancel withdrew without draining")
	}
	entries, err := l.list()
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}

func TestDefaultRootIgnoresXDG(t *testing.T) {
	first, err := defaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_STATE_HOME", filepath.Join(t.TempDir(), "drift"))
	second, err := defaultRoot()
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("XDG changed lock root: %q -> %q", first, second)
	}
}
