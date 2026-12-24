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
	"github.com/kang-sw/devenv/internal/wsdoc"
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

const promptDigestViewLabel = "conventions/ws-view.md"
const promptDigestRecipesLabel = "conventions/ws-view-recipes.md"

// promptDigestConventions is a map-backed convention reader; absent names error.
func promptDigestConventions(view, recipes string) func(string) (string, error) {
	docs := map[string]string{"ws-view": view, "ws-view-recipes": recipes}
	return func(name string) (string, error) {
		if doc, ok := docs[name]; ok {
			return doc, nil
		}
		return "", fmt.Errorf("convention %q not found", name)
	}
}

// Independent framing expectation: versioned header, then path/length/content
// per input in fixed order (two resources, then two conventions).
func expectedPromptBase(executor, grammar, view, recipes string) wsagent.BoardSidecarPromptBase {
	h := sha256.New()
	fmt.Fprintf(h, "board-sidecar-prompt-digest-v2\nfiles:%d\n", 4)
	for _, tc := range []struct{ path, content string }{
		{promptDigestExecutorPath, executor},
		{promptDigestGrammarPath, grammar},
		{promptDigestViewLabel, view},
		{promptDigestRecipesLabel, recipes},
	} {
		fmt.Fprintf(h, "path:%d:%s\ncontent:%d:\n", len(tc.path), tc.path, len(tc.content))
		h.Write([]byte(tc.content))
		h.Write([]byte{'\n'})
	}
	return wsagent.BoardSidecarPromptBase(hex.EncodeToString(h.Sum(nil)))
}

func TestBoardSidecarPromptDigestFramedExactAndAmbiguous(t *testing.T) {
	conv := promptDigestConventions("view-v1", "recipes-v1")
	base, err := boardSidecarPromptBaseFromFS(promptDigestFS("executor-v1", "grammar-v1"), conv)
	if err != nil {
		t.Fatal(err)
	}
	if want := expectedPromptBase("executor-v1", "grammar-v1", "view-v1", "recipes-v1"); base != want {
		t.Fatalf("digest = %q, want framed %q", base, want)
	}
	again, err := boardSidecarPromptBaseFromFS(promptDigestFS("executor-v1", "grammar-v1"), conv)
	if err != nil || again != base {
		t.Fatalf("digest not deterministic: %q vs %q (%v)", again, base, err)
	}
	// Each input changing independently (or swapping) changes the digest.
	for name, tc := range map[string]struct {
		fsx  fstest.MapFS
		conv func(string) (string, error)
	}{
		"executor":      {promptDigestFS("executor-v2", "grammar-v1"), conv},
		"grammar":       {promptDigestFS("executor-v1", "grammar-v2"), conv},
		"swapped":       {promptDigestFS("grammar-v1", "executor-v1"), conv},
		"ws-view":       {promptDigestFS("executor-v1", "grammar-v1"), promptDigestConventions("view-v2", "recipes-v1")},
		"recipes":       {promptDigestFS("executor-v1", "grammar-v1"), promptDigestConventions("view-v1", "recipes-v2")},
		"swapped convs": {promptDigestFS("executor-v1", "grammar-v1"), promptDigestConventions("recipes-v1", "view-v1")},
	} {
		got, err := boardSidecarPromptBaseFromFS(tc.fsx, tc.conv)
		if err != nil || got == base {
			t.Fatalf("%s change kept digest %q (%v)", name, got, err)
		}
	}
	// Length framing rejects repartitioned concatenations across the boundary.
	d0, _ := boardSidecarPromptBaseFromFS(promptDigestFS("ab", "c"), conv)
	d1, _ := boardSidecarPromptBaseFromFS(promptDigestFS("a", "bc"), conv)
	if d0 == d1 {
		t.Fatal("ambiguous concatenation across files collides")
	}
	d0, _ = boardSidecarPromptBaseFromFS(promptDigestFS("a\n", "b"), conv)
	d1, _ = boardSidecarPromptBaseFromFS(promptDigestFS("a", "\nb"), conv)
	if d0 == d1 {
		t.Fatal("separator-shifted contents collide")
	}
	d0, _ = boardSidecarPromptBaseFromFS(promptDigestFS("e", "g"), promptDigestConventions("ab", "c"))
	d1, _ = boardSidecarPromptBaseFromFS(promptDigestFS("e", "g"), promptDigestConventions("a", "bc"))
	if d0 == d1 {
		t.Fatal("ambiguous concatenation across conventions collides")
	}
	// Caller-only inputs are not part of the identity.
	withCaller := promptDigestFS("executor-v1", "grammar-v1")
	withCaller["whiteboard-executor/caller-overlay.md"] = &fstest.MapFile{Data: []byte("caller substitution")}
	withCaller["caller.json"] = &fstest.MapFile{Data: []byte(`{"session_key":"whoever"}`)}
	got, err := boardSidecarPromptBaseFromFS(withCaller, conv)
	if err != nil || got != base {
		t.Fatalf("caller-only files changed digest: %q (%v)", got, err)
	}
}

func TestBoardSidecarPromptDigestConventionReadFailure(t *testing.T) {
	fsx := promptDigestFS("executor-v1", "grammar-v1")
	good := promptDigestConventions("view-v1", "recipes-v1")
	for _, failing := range []string{"ws-view", "ws-view-recipes"} {
		reader := func(name string) (string, error) {
			if name == failing {
				return "", errors.New("read refused")
			}
			return good(name)
		}
		if _, err := boardSidecarPromptBaseFromFS(fsx, reader); err == nil {
			t.Fatalf("%s read failure hashed instead of erroring", failing)
		}
		snap := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) { return fsx, nil }, reader)
		if got := snap(); got != "" {
			t.Fatalf("%s read failure digest = %q, want unavailable", failing, got)
		}
	}
	if _, err := boardSidecarPromptBaseFromFS(fsx, nil); err == nil {
		t.Fatal("nil convention reader hashed instead of erroring")
	}
	if got := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) { return fsx, nil }, nil)(); got != "" {
		t.Fatalf("nil convention reader digest = %q, want unavailable", got)
	}
}

func TestBoardSidecarPromptDigestProductionConventionReader(t *testing.T) {
	t.Setenv(wspackage.EnvDevCheckout, "")
	loader := func() (fs.FS, error) { return wsrsrc.PackageResources("") }
	got := boardSidecarPromptSnapshotFrom(loader, wsdoc.ReadConvention)()
	if got == "" {
		t.Fatal("production digest unavailable over embedded resources")
	}
	mutated := func(name string) (string, error) {
		doc, err := wsdoc.ReadConvention(name)
		if name == "ws-view-recipes" {
			doc += "\nmutation"
		}
		return doc, err
	}
	if other := boardSidecarPromptSnapshotFrom(loader, mutated)(); other == "" || other == got {
		t.Fatalf("mutated recipes reader digest = %q, want distinct from %q", other, got)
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
	}, promptDigestConventions("view-v1", "recipes-v1"))
	prepared := snapshot()
	if prepared != expectedPromptBase("executor-v1", "grammar-v1", "view-v1", "recipes-v1") {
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
	conv := promptDigestConventions("dev-view", "dev-recipes")
	got := boardSidecarPromptSnapshotFrom(loader, conv)()
	if want := expectedPromptBase("dev-executor", "dev-grammar", "dev-view", "dev-recipes"); got != want {
		t.Fatalf("dev checkout digest = %q, want %q", got, want)
	}
	// A broken explicit checkout is unavailable, never a silent embedded
	// fallback with different bytes.
	t.Setenv(wspackage.EnvDevCheckout, filepath.Join(checkout, "missing"))
	if unavailable := boardSidecarPromptSnapshotFrom(loader, conv)(); unavailable != "" {
		t.Fatalf("missing dev checkout digest = %q, want unavailable", unavailable)
	}
	// Embedded bytes (no override) digest differently from the dev pair.
	t.Setenv(wspackage.EnvDevCheckout, "")
	if _, err := os.Stat(filepath.Join(checkout, "agents-plugin-wsflow", "rsrc")); err != nil {
		t.Fatal(err)
	}
	if embedded := boardSidecarPromptSnapshotFrom(loader, conv)(); embedded != "" && embedded == got {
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
		if got := boardSidecarPromptSnapshotFrom(loader, wsdoc.ReadConvention)(); got != "" {
			t.Fatalf("%s: digest = %q, want unavailable", name, got)
		}
	}
	if _, err := boardSidecarPromptBaseFromFS(nil, wsdoc.ReadConvention); err == nil {
		t.Fatal("nil filesystem hashed instead of erroring")
	}
	// Unavailable is distinct from the embedded production pair when the
	// embedded package is present in this build.
	embedded := boardSidecarPromptSnapshotFrom(func() (fs.FS, error) { return wsrsrc.PackageResources("") }, wsdoc.ReadConvention)()
	if embedded != "" {
		if got := boardSidecarPromptSnapshotFrom(cases["loader error"], wsdoc.ReadConvention)(); got == embedded {
			t.Fatal("unavailable snapshot silently fell back to embedded bytes")
		}
	}
}
