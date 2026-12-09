package wslockremote

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fetchTestFixture struct {
	ctx    context.Context
	router *OpenRouter
	errors chan error
}

func newFetchTestFixture(t *testing.T, ws Workspace) *fetchTestFixture {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	a, b := net.Pipe()
	n, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewConn(a, a, n, ConnOptions{})
	worker := NewConn(b, b, n, ConnOptions{})
	if err := ctrl.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	router := NewOpenRouter(ctrl)
	routed := make(chan struct{})
	go func() {
		defer close(routed)
		for m := range ctrl.Controls() {
			router.Route(m)
		}
	}()
	f := &fetchTestFixture{
		ctx:    ctx,
		router: router,
		errors: make(chan error, 16),
	}
	dispatched := make(chan struct{})
	var jobs sync.WaitGroup
	go func() {
		defer close(dispatched)
		for req := range worker.Controls() {
			if req.Type != ControlOpen {
				continue
			}
			jobs.Add(1)
			go func(req Control) {
				defer jobs.Done()
				if err := ws.ServeOpen(ctx, worker.Channel(req.Channel), req); err != nil {
					f.errors <- err
				}
			}(req)
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = ctrl.Close()
		_ = a.Close()
		_ = worker.Close()
		_ = b.Close()
		wstestutil.WaitSignal(t, "fetch router stopped", routed)
		wstestutil.WaitSignal(t, "fetch dispatcher stopped", dispatched)
		joined := make(chan struct{})
		go func() { jobs.Wait(); close(joined) }()
		wstestutil.WaitSignal(t, "fetch handlers joined", joined)
	})
	return f
}

type plainOpenerOnly struct {
	calls int
}

func (o *plainOpenerOnly) Open(context.Context, string, []string, string) (*Channel, error) {
	o.calls++
	return nil, io.ErrUnexpectedEOF
}

func readTarNames(t *testing.T, r io.Reader) []string {
	t.Helper()
	tr := tar.NewReader(r)
	var names []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
		if _, err := io.Copy(io.Discard, tr); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFetchFiltersValidate(t *testing.T) {
	valid := FetchFilters{
		Includes: []string{"*.bin", "dist/*.whl", "out/**/*.exe", "sub/**", "/out/a", "a?b", "[a-z].txt", "/", `a\`},
		Excludes: []string{"*.pdb", "tmp/**", "/out/secret.txt"},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid filters, got %v", err)
	}
	tooMany := make([]string, 129)
	for i := range tooMany {
		tooMany[i] = "f"
	}
	badCases := []struct {
		name    string
		filters FetchFilters
	}{
		{name: "empty_include", filters: FetchFilters{Includes: []string{""}}},
		{name: "untrimmed_include", filters: FetchFilters{Includes: []string{" *.bin"}}},
		{name: "newline_exclude", filters: FetchFilters{Excludes: []string{"*.pdb\n"}}},
		{name: "nul_exclude", filters: FetchFilters{Excludes: []string{"a\x00b"}}},
		{name: "bad_bracket", filters: FetchFilters{Includes: []string{"[a"}}},
		{name: "too_many", filters: FetchFilters{Includes: tooMany}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.filters.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestFetchFiltersMatch(t *testing.T) {
	if !(FetchFilters{}).Empty() {
		t.Fatal("zero FetchFilters must be Empty")
	}
	if !(FetchFilters{}).Match("file.txt", "out/file.txt") {
		t.Fatal("empty filter must match")
	}
	filters := FetchFilters{
		Includes: []string{"*.exe", "sub/*.whl", "/out/keep/**", `win\*.dll`},
		Excludes: []string{"bad.exe", "tmp/**", "/out/keep/secret.txt"},
	}
	if filters.Empty() {
		t.Fatal("non-empty FetchFilters must not be Empty")
	}
	cases := []struct {
		relInFetch string
		relInWork  string
		want       bool
	}{
		{relInFetch: "app.exe", relInWork: "out/app.exe", want: true},
		{relInFetch: "bad.exe", relInWork: "out/bad.exe", want: false},
		{relInFetch: "tmp/app.exe", relInWork: "out/tmp/app.exe", want: false},
		{relInFetch: "sub/a.whl", relInWork: "out/sub/a.whl", want: true},
		{relInFetch: "sub/a.pdb", relInWork: "out/sub/a.pdb", want: false},
		{relInFetch: "keep/data.json", relInWork: "out/keep/data.json", want: true},
		{relInFetch: "keep/secret.txt", relInWork: "out/keep/secret.txt", want: false},
		{relInFetch: "win/mod.dll", relInWork: "out/win/mod.dll", want: true},
		{relInFetch: "other/mod.dll", relInWork: "out/other/mod.dll", want: false},
	}
	for _, tc := range cases {
		if got := filters.Match(tc.relInFetch, tc.relInWork); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.relInFetch, tc.relInWork, got, tc.want)
		}
	}
}

func TestFetchPathsStatusWithFiltersRequiresControlOpenerAndValidPatterns(t *testing.T) {
	ctx := context.Background()
	local := t.TempDir()

	// Legacy Opener works with empty filters.
	plain := &plainOpenerOnly{}
	status := FetchPathsStatusWithFilters(ctx, plain, local, []string{"out/a.txt"}, FetchFilters{})
	if status.State != wslock.FetchFailed || plain.calls != 1 {
		t.Fatalf("expected legacy Open path, got state=%s calls=%d", status.State, plain.calls)
	}

	// Non-empty filters fail closed without calling Open when opener lacks ControlOpener.
	plain.calls = 0
	status = FetchPathsStatusWithFilters(ctx, plain, local, []string{"out/a.txt"}, FetchFilters{Excludes: []string{"*.pdb"}})
	if status.State != wslock.FetchFailed || !strings.Contains(status.Error, "fetch filters") {
		t.Fatalf("expected fail-closed error, got %+v", status)
	}
	if plain.calls != 0 {
		t.Fatalf("plain Opener must not be called for non-empty filters, got %d calls", plain.calls)
	}

	// Invalid filter patterns fail before any OpenControl call.
	f := newFetchTestFixture(t, Workspace{Root: t.TempDir()})
	status = FetchPathsStatusWithFilters(f.ctx, f.router, local, []string{"out"}, FetchFilters{Includes: []string{"[a"}})
	if status.State != wslock.FetchFailed || status.Error == "" {
		t.Fatalf("expected validation error, got %+v", status)
	}
}

func TestOpenRouterOpenControlAndMissingReply(t *testing.T) {
	remote, local := t.TempDir(), t.TempDir()
	f := newFetchTestFixture(t, Workspace{Root: remote})

	status := FetchPathsStatusWithFilters(f.ctx, f.router, local, []string{"absent"}, FetchFilters{Includes: []string{"*.bin"}})
	if status.State != wslock.FetchPartial || !slices.Equal(status.Missing, []string{"absent"}) {
		t.Fatalf("expected missing absent path, got %+v", status)
	}

	// Non-tar_pull open carrying Includes or Excludes must fail closed.
	if _, err := f.router.OpenControl(f.ctx, Control{Kind: "tar_push", Path: "out", Excludes: []string{"*.pdb"}}); err == nil {
		t.Fatal("expected tar_push with open excludes to be rejected")
	}
}

func TestFetchPathsStatusWithFiltersEndToEnd(t *testing.T) {
	remote, local := t.TempDir(), t.TempDir()
	putSync(t, remote, "out/bin/app.bin", "new-bin")
	putSync(t, remote, "out/bin/app.pdb", "remote-pdb")
	putSync(t, remote, "out/tmp/ignored.bin", "ignored")
	putSync(t, remote, "out/sub/keep.whl", "whl-data")
	putSync(t, remote, "out/sub/drop.log", "drop-log")
	putSync(t, remote, "out/empty_other/note.txt", "skip-dir")

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		// Unreadable excluded and non-included regular files must never be opened.
		for _, lockedRel := range []string{"out/bin/app.pdb", "out/sub/drop.log", "out/tmp/ignored.bin"} {
			lockedPath := filepath.Join(remote, filepath.FromSlash(lockedRel))
			mustSync(t, os.Chmod(lockedPath, 0000))
			t.Cleanup(func() { _ = os.Chmod(lockedPath, 0644) })
		}
	}

	putSync(t, local, "out/bin/app.bin", "old-bin")
	putSync(t, local, "out/bin/app.pdb", "local-pdb")
	putSync(t, local, "out/local_extra.txt", "keep-local")

	f := newFetchTestFixture(t, Workspace{Root: remote})
	filters := FetchFilters{
		Includes: []string{"*.bin", "out/sub/*.whl"},
		Excludes: []string{"*.pdb", "tmp/**"},
	}

	// Inspect raw tar archive stream before FetchPathsStatusWithFilters verifies disk effects.
	ch, err := f.router.OpenControl(f.ctx, Control{
		Kind:     "tar_pull",
		Path:     "out",
		Includes: filters.Includes,
		Excludes: filters.Excludes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	gotNames := readTarNames(t, ch)
	if _, err := io.Copy(io.Discard, ch); err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"out", "out/bin", "out/bin/app.bin", "out/sub", "out/sub/keep.whl"}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("filtered tar entries = %v, want %v", gotNames, wantNames)
	}

	status := FetchPathsStatusWithFilters(f.ctx, f.router, local, []string{"out"}, filters)
	if status.State != wslock.FetchOK || !slices.Equal(status.Fetched, []string{"out"}) {
		t.Fatalf("unexpected fetch status: %+v", status)
	}
	assertFetchFile(t, local, "out/bin/app.bin", "new-bin")
	assertFetchFile(t, local, "out/sub/keep.whl", "whl-data")
	assertFetchFile(t, local, "out/bin/app.pdb", "local-pdb")
	assertFetchFile(t, local, "out/local_extra.txt", "keep-local")
	for _, absent := range []string{"out/tmp", "out/sub/drop.log", "out/empty_other"} {
		if _, err := os.Lstat(filepath.Join(local, filepath.FromSlash(absent))); !os.IsNotExist(err) {
			t.Fatalf("expected %q to stay absent locally, err=%v", absent, err)
		}
	}

	// A directory fetch with no matching files retains only its root directory.
	emptyLocal := t.TempDir()
	status = FetchPathsStatusWithFilters(f.ctx, f.router, emptyLocal, []string{"out"}, FetchFilters{Includes: []string{"*.does_not_exist"}})
	if status.State != wslock.FetchOK {
		t.Fatalf("expected FetchOK for empty match, got %+v", status)
	}
	if entries, err := os.ReadDir(filepath.Join(emptyLocal, "out")); err != nil || len(entries) != 0 {
		t.Fatalf("expected empty fetched root directory, entries=%v err=%v", entries, err)
	}

	// Single-file excluded pull produces empty tar cleanly.
	status = FetchPathsStatusWithFilters(f.ctx, f.router, emptyLocal, []string{"out/bin/app.bin"}, FetchFilters{Excludes: []string{"*.bin"}})
	if status.State != wslock.FetchOK {
		t.Fatalf("expected FetchOK for excluded single file, got %+v", status)
	}
	if _, err := os.Lstat(filepath.Join(emptyLocal, "out/bin/app.bin")); !os.IsNotExist(err) {
		t.Fatalf("expected excluded single file not to be created, err=%v", err)
	}
}

func assertFetchFile(t *testing.T, root, rel, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", rel, got, want)
	}
}

func TestServeOpenRemoteLinkRootsProtection(t *testing.T) {
	remote := t.TempDir()
	putSync(t, remote, "out/result.txt", "ok")
	// Simulated linked cache directory whose escaping link would fail scan if not excluded during sync.
	putSync(t, remote, "out/cache/stale.txt", "stale")
	makeSyncLink(t, "../../outside", filepath.Join(remote, "out/cache/ext"))

	// Confirm user exclude quota (128 distinct entries) still permits RemoteLinkRoots projection.
	maxUserExcludes := make([]string, 128)
	for i := range maxUserExcludes {
		maxUserExcludes[i] = fmt.Sprintf("ign-%03d", i)
	}
	f := newFetchTestFixture(t, Workspace{
		Root:            remote,
		Excludes:        maxUserExcludes,
		RemoteLinkRoots: []string{"out/cache"},
	})

	// Directly opening a remote link root or child fails closed on non-tar_pull sync operations.
	for _, tc := range []struct {
		kind string
		path string
	}{
		{kind: "tar_push", path: "out/cache"},
		{kind: "rsync_prepare", path: "out/cache/sub"},
	} {
		if _, err := f.router.Open(f.ctx, tc.kind, nil, tc.path); err == nil {
			t.Fatalf("expected overlap rejection for %s %q", tc.kind, tc.path)
		}
	}

	// Pushing to parent dir with 128 user excludes + RemoteLinkRoots succeeds without quota failure or touching out/cache.
	localSrc := t.TempDir()
	putSync(t, localSrc, "out/new.txt", "uploaded")
	if err := PushSync(f.ctx, f.router, SyncOptions{
		LocalRoot: localSrc,
		Dirs:      []string{"out"},
		Excludes:  []string{"*.tmp"},
		Transport: "tar",
	}); err != nil {
		t.Fatalf("PushSync with 128 user excludes + RemoteLinkRoots: %v", err)
	}
	assertFetchFile(t, remote, "out/new.txt", "uploaded")
	assertFetchFile(t, remote, "out/cache/stale.txt", "stale")
}
