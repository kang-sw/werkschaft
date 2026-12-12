package wsreview

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func stampLockBytes(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(LedgerPath(root))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(raw)
}

type stampLockResult struct {
	duplicate bool
	err       error
}

func TestStampCheckedInterleave(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(map[bool]string{false: "advance", true: "superseded"}[reverse], func(t *testing.T) {
			root := t.TempDir()
			f := reviewTestInitGitWithCommit(t, root)
			h1 := checkpointTestCommit(t, root, "h1")
			h2 := checkpointTestCommit(t, root, "h2")
			if err := Append(root, Entry{Base: f, Head: f, Verdict: VerdictBootstrap}); err != nil {
				t.Fatal(err)
			}
			a, b := Entry{Base: f, Head: h1, Verdict: VerdictPass}, Entry{Base: f, Head: h2, Verdict: VerdictPass}
			if reverse {
				a, b = b, a
			}
			checked, release, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			var workers sync.WaitGroup
			t.Cleanup(func() { unblock(); workers.Wait() })
			ctxA := context.WithValue(context.Background(), ledgerHooksKey{}, ledgerHooks{checked: func() { close(checked); <-release }})
			ctxB := context.WithValue(context.Background(), ledgerHooksKey{}, ledgerHooks{waiting: func() { close(waiting) }})
			resultA, resultB := make(chan stampLockResult, 1), make(chan stampLockResult, 1)
			workers.Add(1)
			go func() {
				defer workers.Done()
				d, e := StampChecked(ctxA, wsgit.ExecRunner{}, root, a)
				resultA <- stampLockResult{d, e}
			}()
			wstestutil.WaitSignal(t, "A checked while holding ledger lock", checked)
			before := stampLockBytes(t, root)
			workers.Add(1)
			go func() {
				defer workers.Done()
				d, e := StampChecked(ctxB, wsgit.ExecRunner{}, root, b)
				resultB <- stampLockResult{d, e}
			}()
			// waiting fires only after TryLock failed, proving B reached the held
			// mutex rather than merely being scheduled near a pre-lock callback.
			wstestutil.WaitSignal(t, "B contends on A's ledger lock", waiting)
			if got := stampLockBytes(t, root); got != before {
				t.Fatal("B wrote while A held lock")
			}
			select {
			case r := <-resultB:
				t.Fatalf("B completed while A held lock: %+v", r)
			default:
			}
			unblock()
			workers.Wait()
			if r := <-resultA; r.err != nil || r.duplicate {
				t.Fatalf("A: %+v", r)
			}
			r := <-resultB
			if reverse {
				if r.err == nil || !strings.Contains(r.err.Error(), "refused: superseded") {
					t.Fatalf("B: %+v", r)
				}
			} else if r.err != nil || r.duplicate {
				t.Fatalf("B: %+v", r)
			}
			entries := ParseEntries(stampLockBytes(t, root))
			want := []Entry{{Base: f, Head: f, Verdict: VerdictBootstrap}, a}
			if !reverse {
				want = append(want, b)
			}
			if !reflect.DeepEqual(entries, want) {
				t.Fatalf("entries=%+v want=%+v", entries, want)
			}
			frontier, found, err := Frontier(root)
			if err != nil || !found || frontier.Head != h2 {
				t.Fatalf("frontier=%+v found=%v err=%v", frontier, found, err)
			}
		})
	}
}

func TestStampCheckedConcurrentDuplicate(t *testing.T) {
	root := t.TempDir()
	f := reviewTestInitGitWithCommit(t, root)
	h := checkpointTestCommit(t, root, "h")
	e := Entry{Base: f, Head: h, Verdict: VerdictPass, Ref: "review"}
	start := make(chan struct{})
	results := make(chan stampLockResult, 2)
	var workers sync.WaitGroup
	workers.Add(2)
	for i := 0; i < 2; i++ {
		go func() {
			defer workers.Done()
			<-start
			d, err := StampChecked(context.Background(), wsgit.ExecRunner{}, root, e)
			results <- stampLockResult{d, err}
		}()
	}
	close(start)
	workers.Wait()
	duplicates := 0
	for i := 0; i < 2; i++ {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.duplicate {
			duplicates++
		}
	}
	if duplicates != 1 {
		t.Fatalf("duplicates=%d", duplicates)
	}
	if got := ParseEntries(stampLockBytes(t, root)); !reflect.DeepEqual(got, []Entry{e}) {
		t.Fatalf("entries=%+v", got)
	}
}

func TestStampCheckedBootstrapSerializes(t *testing.T) {
	// Start without a ledger: bootstrap must observe the checked append, then
	// become a no-op instead of adding its HEAD floor after the pass.
	root := t.TempDir()
	f := reviewTestInitGitWithCommit(t, root)
	h := checkpointTestCommit(t, root, "h")
	checked, release, waiting := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	var workers sync.WaitGroup
	t.Cleanup(func() { unblock(); workers.Wait() })
	ctxA := context.WithValue(context.Background(), ledgerHooksKey{}, ledgerHooks{checked: func() { close(checked); <-release }})
	ctxB := context.WithValue(context.Background(), ledgerHooksKey{}, ledgerHooks{waiting: func() { close(waiting) }})
	stamped := make(chan error, 1)
	type bootResult struct {
		entry   Entry
		created bool
		err     error
	}
	booted := make(chan bootResult, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		_, err := StampChecked(ctxA, wsgit.ExecRunner{}, root, Entry{Base: f, Head: h, Verdict: VerdictPass})
		stamped <- err
	}()
	wstestutil.WaitSignal(t, "stamp checked", checked)
	workers.Add(1)
	go func() {
		defer workers.Done()
		e, c, err := BootstrapWith(ctxB, wsgit.ExecRunner{}, root)
		booted <- bootResult{e, c, err}
	}()
	wstestutil.WaitSignal(t, "bootstrap contends on stamp lock", waiting)
	if got := stampLockBytes(t, root); got != "" {
		t.Fatalf("premature write: %s", got)
	}
	unblock()
	workers.Wait()
	if err := <-stamped; err != nil {
		t.Fatal(err)
	}
	b := <-booted
	if b.err != nil || b.created || b.entry.Verdict != VerdictPass {
		t.Fatalf("bootstrap=%+v", b)
	}
	if entries := ParseEntries(stampLockBytes(t, root)); len(entries) != 1 {
		t.Fatalf("entries=%+v", entries)
	}
}

func TestStampOrderLedgerCanonicalKey(t *testing.T) {
	root := t.TempDir()
	key := canonicalLedgerPath(root)
	if got := canonicalLedgerPath(filepath.Join(root, "missing", "..")); got != key {
		t.Fatalf("clean alias: %s != %s", got, key)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if got := canonicalLedgerPath(alias); got != key {
		t.Fatalf("absent ledger alias: %s != %s", got, key)
	}
	if err := Append(root, Entry{Base: "abcdef0", Head: "abcdef1", Verdict: VerdictPass}); err != nil {
		t.Fatal(err)
	}
	if got := canonicalLedgerPath(alias); got != key {
		t.Fatalf("created ledger alias: %s != %s", got, key)
	}
	if runtime.GOOS == "windows" {
		if got := canonicalLedgerPath(strings.ToUpper(root)); got != key {
			t.Fatalf("case alias: %s != %s", got, key)
		}
	}
}
