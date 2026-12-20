package mcp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wspackage"
	"github.com/kang-sw/devenv/internal/wsrsrc"
)

const promptDigestExecutorPath = "whiteboard-executor/whiteboard-executor.md"
const promptDigestGrammarPath = "whiteboard/whiteboard.md"

func promptDigestFS(executor, grammar string) fstest.MapFS {
	return fstest.MapFS{
		promptDigestExecutorPath: &fstest.MapFile{Data: []byte(executor)},
		promptDigestGrammarPath:  &fstest.MapFile{Data: []byte(grammar)},
	}
}

// Independent framing expectation: versioned header, then path/length/content
// per file in fixed order.
func expectedPromptBase(executor, grammar string) wsagent.BoardSidecarPromptBase {
	h := sha256.New()
	fmt.Fprintf(h, "board-sidecar-prompt-digest-v1\nfiles:%d\n", 2)
	for _, tc := range []struct{ path, content string }{
		{promptDigestExecutorPath, executor},
		{promptDigestGrammarPath, grammar},
	} {
		fmt.Fprintf(h, "path:%d:%s\ncontent:%d:\n", len(tc.path), tc.path, len(tc.content))
		h.Write([]byte(tc.content))
		h.Write([]byte{'\n'})
	}
	return wsagent.BoardSidecarPromptBase(hex.EncodeToString(h.Sum(nil)))
}

func TestBoardSidecarPromptDigestFramedExactAndAmbiguous(t *testing.T) {
	base, err := boardSidecarPromptBaseFromFS(promptDigestFS("executor-v1", "grammar-v1"))
	if err != nil {
		t.Fatal(err)
	}
	if want := expectedPromptBase("executor-v1", "grammar-v1"); base != want {
		t.Fatalf("digest = %q, want framed %q", base, want)
	}
	again, err := boardSidecarPromptBaseFromFS(promptDigestFS("executor-v1", "grammar-v1"))
	if err != nil || again != base {
		t.Fatalf("digest not deterministic: %q vs %q (%v)", again, base, err)
	}
	// Either resource changing independently changes the digest.
	for name, fsx := range map[string]fstest.MapFS{
		"executor": promptDigestFS("executor-v2", "grammar-v1"),
		"grammar":  promptDigestFS("executor-v1", "grammar-v2"),
		"swapped":  promptDigestFS("grammar-v1", "executor-v1"),
	} {
		got, err := boardSidecarPromptBaseFromFS(fsx)
		if err != nil || got == base {
			t.Fatalf("%s change kept digest %q (%v)", name, got, err)
		}
	}
	// Length framing rejects repartitioned concatenations across the boundary.
	pairs := [][2]string{{"ab", "c"}, {"a", "bc"}}
	d0, _ := boardSidecarPromptBaseFromFS(promptDigestFS(pairs[0][0], pairs[0][1]))
	d1, _ := boardSidecarPromptBaseFromFS(promptDigestFS(pairs[1][0], pairs[1][1]))
	if d0 == d1 {
		t.Fatal("ambiguous concatenation across files collides")
	}
	d0, _ = boardSidecarPromptBaseFromFS(promptDigestFS("a\n", "b"))
	d1, _ = boardSidecarPromptBaseFromFS(promptDigestFS("a", "\nb"))
	if d0 == d1 {
		t.Fatal("separator-shifted contents collide")
	}
	// Caller-only inputs are not part of the identity: extra caller files in
	// the same tree never change the base-resource digest.
	withCaller := promptDigestFS("executor-v1", "grammar-v1")
	withCaller["whiteboard-executor/caller-overlay.md"] = &fstest.MapFile{Data: []byte("caller substitution")}
	withCaller["caller.json"] = &fstest.MapFile{Data: []byte(`{"session_key":"whoever"}`)}
	got, err := boardSidecarPromptBaseFromFS(withCaller)
	if err != nil || got != base {
		t.Fatalf("caller-only files changed digest: %q (%v)", got, err)
	}
}

type promptDigestRefusingFS struct {
	inner  fs.FS
	mu     sync.Mutex
	refuse bool
	reads  atomic.Int64
}

func (r *promptDigestRefusingFS) Open(name string) (fs.File, error) {
	r.reads.Add(1)
	r.mu.Lock()
	refuse := r.refuse
	r.mu.Unlock()
	if refuse {
		return nil, errors.New("reads refused after preparation")
	}
	return r.inner.Open(name)
}

func (r *promptDigestRefusingFS) refuseReads() {
	r.mu.Lock()
	r.refuse = true
	r.mu.Unlock()
}

func TestBoardSidecarPromptSnapshotPreparedOnceAndRefusesLaterReads(t *testing.T) {
	root := &promptDigestRefusingFS{inner: promptDigestFS("executor-v1", "grammar-v1")}
	var loads atomic.Int64
	snapshot := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) {
		loads.Add(1)
		return root, nil
	})
	prepared := snapshot()
	if prepared != expectedPromptBase("executor-v1", "grammar-v1") {
		t.Fatalf("prepared = %q", prepared)
	}
	readsAtPrep := root.reads.Load()
	// After preparation the source may refuse every read (dev edits, removed
	// checkout): dispatch-time snapshot calls must not touch it again.
	root.refuseReads()
	for range 3 {
		if got := snapshot(); got != prepared {
			t.Fatalf("snapshot after refused reads = %q, want %q", got, prepared)
		}
	}
	if got := root.reads.Load(); got != readsAtPrep {
		t.Fatalf("snapshot re-read its source after preparation: reads %d -> %d", readsAtPrep, got)
	}
	if got := loads.Load(); got != 1 {
		t.Fatalf("loader called %d times, want exactly once", got)
	}
}

func TestBoardSidecarPromptSnapshotDevCheckoutHonored(t *testing.T) {
	checkout := t.TempDir()
	mustWrite(t, checkout, filepath.Join("agents-plugin-wsflow", "rsrc", promptDigestExecutorPath), "dev-executor")
	mustWrite(t, checkout, filepath.Join("agents-plugin-wsflow", "rsrc", promptDigestGrammarPath), "dev-grammar")
	// Explicit daemon-process dev checkout, honored via the package selector
	// (wsrsrc via wspackage). The loader seam never touches the process-wide
	// snapshot global.
	t.Setenv(wspackage.EnvDevCheckout, checkout)
	loader := func() (fs.FS, error) { return wsrsrc.PackageResources("") }
	got := boardSidecarPromptSnapshotFrom(loader)()
	if want := expectedPromptBase("dev-executor", "dev-grammar"); got != want {
		t.Fatalf("dev checkout digest = %q, want %q", got, want)
	}
	// A broken explicit checkout is unavailable, never a silent embedded
	// fallback with different bytes.
	t.Setenv(wspackage.EnvDevCheckout, filepath.Join(checkout, "missing"))
	if unavailable := boardSidecarPromptSnapshotFrom(loader)(); unavailable != "" {
		t.Fatalf("missing dev checkout digest = %q, want unavailable", unavailable)
	}
	// Embedded bytes (no override) digest differently from the dev pair.
	t.Setenv(wspackage.EnvDevCheckout, "")
	if _, err := os.Stat(filepath.Join(checkout, "agents-plugin-wsflow", "rsrc")); err != nil {
		t.Fatal(err)
	}
	if embedded := boardSidecarPromptSnapshotFrom(loader)(); embedded != "" && embedded == got {
		t.Fatal("dev checkout digest fell back to embedded bytes")
	}
}

func TestBoardSidecarPromptSnapshotUnavailableNoFallback(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	cases := map[string]func() (fs.FS, error){
		"loader error": func() (fs.FS, error) { return nil, errors.New("no package") },
		"nil loader":   nil,
		"missing grammar": func() (fs.FS, error) {
			return fstest.MapFS{promptDigestExecutorPath: &fstest.MapFile{Data: []byte("x")}}, nil
		},
		"missing executor": func() (fs.FS, error) {
			return fstest.MapFS{promptDigestGrammarPath: &fstest.MapFile{Data: []byte("x")}}, nil
		},
		"nil filesystem": func() (fs.FS, error) { return nil, nil },
	}
	for name, loader := range cases {
		if got := boardSidecarPromptSnapshotFrom(loader)(); got != "" {
			t.Fatalf("%s: digest = %q, want unavailable", name, got)
		}
	}
	if _, err := boardSidecarPromptBaseFromFS(nil); err == nil {
		t.Fatal("nil filesystem hashed instead of erroring")
	}
	// Unavailable is distinct from the embedded production pair when the
	// embedded package is present in this build.
	embedded := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) { return wsrsrc.PackageResources("") })()
	if embedded != "" {
		if got := boardSidecarPromptSnapshotFrom(cases["loader error"])(); got == embedded {
			t.Fatal("unavailable snapshot silently fell back to embedded bytes")
		}
	}
}
