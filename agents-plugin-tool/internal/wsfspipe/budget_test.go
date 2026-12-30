package wsfspipe

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func pipeTestSizedFile(t *testing.T, dir string, size int64) {
	t.Helper()
	f, err := os.Create(filepath.Join(dir, "input"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
}

func TestPipeBudgetTimeoutValidation(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	for _, timeout := range []time.Duration{-1, MaxTimeout + 1} {
		i, err := newInvocation(context.Background(), Options{Dir: dir, Timeout: timeout, Guard: &pipeTestGuard{}})
		if err == nil {
			i.finish(0)
			t.Fatalf("admitted timeout %v", timeout)
		}
	}
	for _, timeout := range []time.Duration{0, MaxTimeout} {
		i, err := newInvocation(context.Background(), Options{Dir: dir, Timeout: timeout, Guard: &pipeTestGuard{}})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := i.ctx.Deadline(); !ok {
			t.Fatal("missing invocation deadline")
		}
		if result := i.finish(0); result.ExitCode != 0 {
			t.Fatalf("valid timeout: %+v", result)
		}
	}
}

func TestPipeBudgetTimeout(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	// Exercise a real intentional timeout-error path through the invocation.
	parent, cancel := wstestutil.ShortTimeoutContext(t, 25*time.Millisecond)
	defer cancel()
	var mu sync.Mutex
	var codes []string
	i, err := newInvocation(parent, Options{Dir: dir, Guard: &pipeTestGuard{}, Report: func(code string) {
		mu.Lock()
		codes = append(codes, code)
		mu.Unlock()
	}})
	if err != nil {
		// Admission itself is allowed to race the intentional expired parent.
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		return
	}
	t.Cleanup(func() { i.finish(0) })
	wstestutil.WaitSignal(t, "pipeline deadline cancellation", i.ctx.Done())
	result := i.finish(0)
	mu.Lock()
	defer mu.Unlock()
	if result.ExitCode == 0 || len(codes) != 1 || codes[0] != reasonTimeout {
		t.Fatalf("timeout: %+v %v", result, codes)
	}
}

func TestPipeBudgetInvocationTimeout(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	var code string
	i, err := newInvocation(context.Background(), Options{Dir: dir, Timeout: 25 * time.Millisecond, Guard: &pipeTestGuard{}, Report: func(reason string) { code = reason }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { i.finish(0) })
	wstestutil.WaitSignal(t, "own timeout", i.ctx.Done())
	result := i.finish(0)
	if result.ExitCode == 0 || code != reasonTimeout {
		t.Fatalf("own timeout: %+v %q", result, code)
	}
}

func TestPipeBudgetCancellationClosesHandles(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "file", "hello")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var code string
	i, err := newInvocation(ctx, Options{Dir: dir, Guard: &pipeTestGuard{}, Report: func(reason string) { code = reason }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { i.finish(0) })
	r, err := i.vfs.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	wstestutil.WaitSignal(t, "cancellation cleanup joined", i.joined)
	if _, err := r.Read(make([]byte, 1)); !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancellation: %v", err)
	}
	i.mu.Lock()
	count := i.openCount
	i.mu.Unlock()
	if count != 0 {
		t.Fatalf("handles retained on cancellation: %d", count)
	}
	if result := i.finish(0); result.ExitCode == 0 || code != reasonCancelled {
		t.Fatalf("cancellation: %+v %q", result, code)
	}
}

func TestPipeBudgetInputBoundary(t *testing.T) {
	for _, extra := range []int64{0, 1} {
		t.Run(map[int64]string{0: "exact", 1: "overflow"}[extra], func(t *testing.T) {
			dir := wstestutil.CanonicalTempDir(t)
			pipeTestSizedFile(t, dir, MaxInput+extra)
			var code string
			i := pipeTestInvocation(t, dir, &pipeTestGuard{}, func(reason string) { code = reason })
			// Directory and Stat metadata must not reduce the file-only cap.
			if _, err := i.vfs.ReadDir("."); err != nil {
				t.Fatal(err)
			}
			if _, err := i.vfs.Stat("input"); err != nil {
				t.Fatal(err)
			}
			r, err := i.vfs.Open("input")
			if err != nil {
				t.Fatal(err)
			}
			n, readErr := io.Copy(io.Discard, r)
			r.Close()
			if n != MaxInput {
				t.Fatalf("read bytes=%d want %d", n, MaxInput)
			}
			result := i.finish(0)
			if extra == 0 {
				if readErr != nil || result.ExitCode != 0 || code != "" {
					t.Fatalf("exact input failed: %v %+v %q", readErr, result, code)
				}
			} else if !errors.Is(readErr, errInputLimit) || result.ExitCode == 0 || code != reasonInputLimit {
				t.Fatalf("overflow escaped: %v %+v %q", readErr, result, code)
			}
		})
	}
}

func TestPipeBudgetInputCombinedConcurrent(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestSizedFile(t, dir, MaxInput)
	var codes atomic.Int32
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, func(reason string) {
		if reason == reasonInputLimit {
			codes.Add(1)
		}
	})
	var readers []io.ReadCloser
	for n := 0; n < 4; n++ {
		r, err := i.vfs.Open("input")
		if err != nil {
			t.Fatal(err)
		}
		readers = append(readers, r)
	}
	var bytes atomic.Int64
	var wg sync.WaitGroup
	for _, r := range readers {
		wg.Add(1)
		go func(r io.ReadCloser) {
			defer wg.Done()
			n, _ := io.Copy(io.Discard, r)
			bytes.Add(n)
			r.Close()
		}(r)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "combined readers joined", done)
	if bytes.Load() != MaxInput {
		t.Fatalf("combined input count=%d", bytes.Load())
	}
	if result := i.finish(0); result.ExitCode == 0 || codes.Load() != 1 {
		t.Fatalf("combined overflow: %+v codes=%d", result, codes.Load())
	}
}

func TestPipeBudgetOpenLimit(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "file", "")
	var code string
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, func(reason string) { code = reason })
	var readers []io.ReadCloser
	for n := 0; n < MaxOpen; n++ {
		r, err := i.vfs.Open("file")
		if err != nil {
			t.Fatalf("open %d: %v", n, err)
		}
		readers = append(readers, r)
	}
	if _, err := i.vfs.Stat("file"); !errors.Is(err, errOpenLimit) {
		t.Fatalf("stat bypassed handle cap: %v", err)
	}
	if result := i.finish(0); result.ExitCode == 0 || code != reasonOpenLimit {
		t.Fatalf("open cap: %+v %q", result, code)
	}
	for _, r := range readers {
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
	i.mu.Lock()
	count := i.openCount
	i.mu.Unlock()
	if count != 0 {
		t.Fatalf("open count after finish: %d", count)
	}
}

func TestPipeBudgetDirectoriesCountAsHandles(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "file", "")
	g := &pipeTestGuard{}
	i := pipeTestInvocation(t, dir, g, nil)
	for n := 0; n < MaxOpen-1; n++ {
		r, err := i.vfs.Open("file")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	g.opened = func(f *os.File, info fs.FileInfo) (string, error) {
		if info.IsDir() {
			close(entered)
			<-release
		}
		return f.Name(), nil
	}
	dirDone := make(chan struct{})
	go func() { defer close(dirDone); _, _ = i.vfs.ReadDir(".") }()
	wstestutil.WaitSignal(t, "directory handle acquired", entered)
	i.mu.Lock()
	count := i.openCount
	i.mu.Unlock()
	if count != MaxOpen {
		t.Errorf("directory not counted: %d", count)
	}
	// reserveHandle is the shared path for files, Stat, cd and directories.
	if err := i.reserveHandle(); !errors.Is(err, errOpenLimit) {
		t.Errorf("directory cap bypassed: %v", err)
	}
	unblock()
	wstestutil.WaitSignal(t, "directory stage joined", dirDone)
	if result := i.finish(0); result.ExitCode == 0 {
		t.Fatalf("directory cap erased: %+v", result)
	}
}

func TestPipeBudgetDirectoryMetadataBound(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "hidden", "")
	g := &pipeTestGuard{hide: func(string, string, fs.DirEntry) bool { return true }}
	var code string
	i := pipeTestInvocation(t, dir, g, func(reason string) { code = reason })
	i.dirBytes = MaxInput - len("hidden") - 64
	entries, err := i.vfs.ReadDir(".")
	if err != nil || len(entries) != 0 || i.dirBytes != MaxInput {
		t.Fatalf("metadata exact cap: %+v %v %d", entries, err, i.dirBytes)
	}
	if _, err := i.vfs.ReadDir("."); !errors.Is(err, errInputLimit) {
		t.Fatalf("hidden metadata escaped budget: %v", err)
	}
	if result := i.finish(0); result.ExitCode == 0 || code != reasonInputLimit {
		t.Fatalf("metadata cap: %+v %q", result, code)
	}
}

func TestPipeBudgetGuardAndReportSerialized(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	pipeTestFile(t, dir, "file", "")
	g := &pipeTestGuard{}
	var inCallback atomic.Bool
	var overlap atomic.Bool
	i := pipeTestInvocation(t, dir, g, func(string) {
		if !inCallback.CompareAndSwap(false, true) {
			overlap.Store(true)
		}
		inCallback.Store(false)
	})
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	g.path = func(string) error {
		if !inCallback.CompareAndSwap(false, true) {
			overlap.Store(true)
		}
		close(entered)
		<-release
		inCallback.Store(false)
		return nil
	}
	openDone := make(chan struct{})
	go func() { defer close(openDone); _, _ = i.vfs.Stat("file") }()
	wstestutil.WaitSignal(t, "guard entered", entered)
	failDone := make(chan struct{})
	go func() { defer close(failDone); i.Fail(reasonInputLimit) }()
	wstestutil.WaitSignal(t, "failure cancellation published before report", i.ctx.Done())
	unblock()
	wstestutil.WaitSignal(t, "guard stage joined", openDone)
	wstestutil.WaitSignal(t, "serialized report joined", failDone)
	if overlap.Load() {
		t.Fatal("guard and report overlapped")
	}
	if result := i.finish(0); result.ExitCode == 0 {
		t.Fatalf("failure disappeared: %+v", result)
	}
}

func TestPipeBudgetFinishAndReasonSanitization(t *testing.T) {
	dir := wstestutil.CanonicalTempDir(t)
	var codes []string
	i := pipeTestInvocation(t, dir, &pipeTestGuard{}, func(reason string) { codes = append(codes, reason) })
	i.Fail("private /host/path")
	i.Fail(reasonInputLimit)
	first, second := i.finish(0), i.finish(8)
	if first.ExitCode == 0 || first.ExitCode != second.ExitCode || len(codes) != 1 || codes[0] != "runtime_refused" {
		t.Fatalf("finish/reason: %+v %+v %v", first, second, codes)
	}
}
