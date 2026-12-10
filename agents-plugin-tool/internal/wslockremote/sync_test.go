package wslockremote

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The production control router belongs to the orchestration layer. This
// deliberately serial test Opener routes opened replies on one Conn pair.
// Handler failures also wake Open if rejection happened before opened.
type syncFixture struct {
	t                  *testing.T
	ctx                context.Context
	controller, worker *Conn
	errors             chan error
	record             *syncRecorder
}
type syncRecorder struct {
	io.Writer
	mu   sync.Mutex
	data []byte
}

func (r *syncRecorder) Write(p []byte) (int, error) {
	if len(p) >= frameHeaderSize && p[20] == FrameData {
		r.mu.Lock()
		r.data = append(r.data, p[frameHeaderSize:]...)
		r.mu.Unlock()
	}
	return r.Writer.Write(p)
}
func (r *syncRecorder) take() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.data
	r.data = nil
	return b
}

func newSyncFixture(t *testing.T, root string, policies ...string) *syncFixture {
	t.Helper()
	policy, err := symlinkPolicy(policies)
	if err != nil {
		t.Fatal(err)
	}
	return newWorkspaceFixture(t, Workspace{Root: root, SymlinkPolicy: policy})
}

func newWorkspaceFixture(t *testing.T, w Workspace) *syncFixture {
	t.Helper()
	var err error
	if w.SymlinkPolicy, err = symlinkPolicy([]string{w.SymlinkPolicy}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 2*time.Minute))
	a, b := net.Pipe()
	n, err := NewNonce()
	if err != nil {
		t.Fatal(err)
	}
	record := &syncRecorder{Writer: a}
	f := &syncFixture{t: t, ctx: ctx, controller: NewConn(a, record, n, ConnOptions{}), worker: NewConn(b, b, n, ConnOptions{}), errors: make(chan error, 16), record: record}
	if err := f.controller.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.worker.Start(ctx); err != nil {
		t.Fatal(err)
	}
	dispatched := make(chan struct{})
	var jobs sync.WaitGroup
	go func() {
		defer close(dispatched)
		for req := range f.worker.Controls() {
			if req.Type != ControlOpen {
				continue
			}
			jobs.Add(1)
			go func(req Control) {
				defer jobs.Done()
				if err := w.ServeOpen(ctx, f.worker.Channel(req.Channel), req); err != nil {
					f.errors <- err
				}
			}(req)
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = f.controller.Close()
		_ = a.Close()
		_ = f.worker.Close()
		_ = b.Close()
		wstestutil.WaitSignal(t, "sync dispatcher stopped", dispatched)
		joined := make(chan struct{})
		go func() { jobs.Wait(); close(joined) }()
		wstestutil.WaitSignal(t, "sync handlers joined", joined)
	})
	return f
}

func (f *syncFixture) SendControl(m Control) error { return f.controller.SendControl(m) }
func (f *syncFixture) Open(ctx context.Context, kind string, argv []string, p string) (*Channel, error) {
	id := f.controller.NextChannel()
	ch := f.controller.Channel(id)
	if err := f.controller.SendControl(Control{Type: ControlOpen, Channel: id, Kind: kind, Argv: argv, Path: p}); err != nil {
		return nil, err
	}
	select {
	case m := <-f.controller.Controls():
		if m.Type != ControlOpened || m.Channel != id {
			return nil, fmt.Errorf("unexpected opened reply %+v", m)
		}
		return ch, nil
	case err := <-f.errors:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func putSync(t *testing.T, root, name, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(p, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}
func mustSync(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tarContent(t *testing.T, b []byte) map[string]int64 {
	t.Helper()
	r := bytes.NewReader(b)
	for {
		m, err := readMessage(r)
		mustSync(t, err)
		if m.Done {
			break
		}
	}
	tr := tar.NewReader(r)
	content := map[string]int64{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		mustSync(t, err)
		if h.Typeflag == tar.TypeReg && h.PAXRecords[metadataKey] != "1" {
			content[h.Name] = h.Size
		}
	}
	return content
}

func TestSyncTarIncremental(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "tree/a", "payload")
	putSync(t, local, "tree/b", "other")
	f := newSyncFixture(t, remote)
	opts := SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar"}
	mustSync(t, PushSync(f.ctx, f, opts))
	content := tarContent(t, f.record.take())
	if len(content) != 2 {
		t.Fatalf("initial content=%v", content)
	}
	mustSync(t, PushSync(f.ctx, f, opts))
	if content := tarContent(t, f.record.take()); len(content) != 0 {
		t.Fatalf("unchanged content=%v", content)
	}
	stamp := time.Unix(1700000100, 0)
	mustSync(t, os.Chtimes(filepath.Join(local, "tree/a"), stamp, stamp))
	mustSync(t, PushSync(f.ctx, f, opts))
	if content := tarContent(t, f.record.take()); len(content) != 0 {
		t.Fatalf("identical touched content=%v", content)
	}
	info, err := os.Stat(filepath.Join(remote, "tree/a"))
	mustSync(t, err)
	if !info.ModTime().Equal(stamp) {
		t.Fatal("metadata was not updated")
	}
	putSync(t, local, "tree/b", "changed content")
	mustSync(t, PushSync(f.ctx, f, opts))
	content = tarContent(t, f.record.take())
	if len(content) != 1 || content["b"] != 15 {
		t.Fatalf("edited content=%v", content)
	}
}

func TestSyncTarDeletesExcludesAndTypes(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	for _, name := range []string{"tree/keep", "tree/delete", "tree/sub/x", "tree/ignored.o", "tree/node_modules/local", "tree/anchored/a"} {
		putSync(t, local, name, name)
	}
	putSync(t, remote, "tree/node_modules/cache", "cache")
	putSync(t, remote, "tree/anchored/remote", "cache")
	putSync(t, remote, "tree/remote.o", "cache")
	f := newSyncFixture(t, remote)
	opts := SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar", Excludes: []string{"*.o", "node_modules/", "/anchored/"}}
	mustSync(t, PushSync(f.ctx, f, opts))
	mustSync(t, os.Remove(filepath.Join(local, "tree/delete")))
	mustSync(t, os.RemoveAll(filepath.Join(local, "tree/sub")))
	mustSync(t, PushSync(f.ctx, f, opts))
	for _, name := range []string{"tree/delete", "tree/sub", "tree/ignored.o", "tree/node_modules/local", "tree/anchored/a"} {
		if _, err := os.Lstat(filepath.Join(remote, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected remote %s: %v", name, err)
		}
	}
	for _, name := range []string{"tree/keep", "tree/remote.o", "tree/node_modules/cache", "tree/anchored/remote"} {
		if _, err := os.Stat(filepath.Join(remote, name)); err != nil {
			t.Fatal(err)
		}
	}
	// A directory-to-file replacement also removes its obsolete descendants.
	putSync(t, local, "tree/type/child", "old")
	mustSync(t, PushSync(f.ctx, f, opts))
	mustSync(t, os.RemoveAll(filepath.Join(local, "tree/type")))
	putSync(t, local, "tree/type", "new")
	mustSync(t, PushSync(f.ctx, f, opts))
}

func TestFetchPathsSameRelativePathsAndNoDeletes(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, remote, "build/file", "new")
	putSync(t, remote, "artifacts/nested/file", "artifact")
	putSync(t, local, "build/file", "old")
	putSync(t, local, "artifacts/nested/file", "old")
	putSync(t, local, "artifacts/keep", "keep")
	f := newSyncFixture(t, remote)
	mustSync(t, FetchPaths(f.ctx, f, local, []string{"build/file", "artifacts"}))
	for name, want := range map[string]string{"build/file": "new", "artifacts/nested/file": "artifact", "artifacts/keep": "keep"} {
		got, err := os.ReadFile(filepath.Join(local, name))
		mustSync(t, err)
		if string(got) != want {
			t.Fatalf("%s=%q", name, got)
		}
	}
}

func TestValidateRelPathAndExcludes(t *testing.T) {
	for _, p := range []string{"", ".", "/x", "//host/x", `\x`, `C:\x`, `C:/x`, `C:x`, "a/../b", "..", `a\b`, "a\x00b", "a\nb", "a\tb", "CON", "x/nul.txt", "LPT9", "COM¹", "a.", "a ", "x:y", "a?", "a*"} {
		if _, err := ValidateRelPath(p); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if got, err := ValidateRelPath("a/./b//"); err != nil || got != "a/b" {
		t.Fatalf("clean=%q %v", got, err)
	}
	for _, p := range []string{"*.o", "node_modules", "/a/b", "cache/", "/a/b/", "a?"} {
		mustSync(t, validateExcludes([]string{p}))
	}
	for _, p := range []string{"", "/", "[ab]", "/../a", `a\b`, "a/**b"} {
		if err := validateExcludes([]string{p}); err == nil {
			t.Errorf("accepted exclude %q", p)
		}
	}
	if !excluded("a/cache/x", false, []string{"cache/"}) || excluded("a/cache", false, []string{"cache/"}) || excluded("x/a/file", false, []string{"/a"}) {
		t.Fatal("exclude subset disagrees")
	}
	if ChooseTransport("rsync", true) != "rsync" || ChooseTransport("", true) != "tar" || ChooseTransport("rsync", false) != "tar" {
		t.Fatal("transport choice")
	}
}

func craftedTar(t *testing.T, headers ...*tar.Header) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, h := range headers {
		mustSync(t, tw.WriteHeader(h))
		if h.Size > 0 {
			_, err := tw.Write(bytes.Repeat([]byte("x"), int(h.Size)))
			mustSync(t, err)
		}
	}
	mustSync(t, tw.Close())
	return b.Bytes()
}
func TestSyncReceiverRejectsCraftedTar(t *testing.T) {
	for name, headers := range map[string][]*tar.Header{
		"parent": {{Name: "../x", Typeflag: tar.TypeReg}}, "absolute": {{Name: "/x", Typeflag: tar.TypeReg}},
		"link then file": {{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../out"}, {Name: "link/file", Typeflag: tar.TypeReg, Size: 1}},
		"absolute link":  {{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/out"}},
		"hardlink":       {{Name: "link", Typeflag: tar.TypeLink, Linkname: "../out"}},
		"device":         {{Name: "dev", Typeflag: tar.TypeChar}}, "fifo": {{Name: "pipe", Typeflag: tar.TypeFifo}},
		"windows path": {{Name: "C:/x", Typeflag: tar.TypeReg}}, "reserved": {{Name: "aux.txt", Typeflag: tar.TypeReg}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			err := applyTar(context.Background(), root, bytes.NewReader(craftedTar(t, headers...)), "", nil, nil)
			if err == nil {
				t.Fatal("accepted hostile tar")
			}
		})
	}
}

func makeSyncLink(t *testing.T, target, p string) {
	t.Helper()
	if err := os.Symlink(target, p); err != nil {
		t.Fatalf("fixture requires symlink support: %v", err)
	}
}
func TestSyncAndFetchRejectEscapingLinks(t *testing.T) {
	for _, target := range []string{"../../out", "/absolute"} {
		t.Run(target, func(t *testing.T) {
			local, remote := t.TempDir(), t.TempDir()
			putSync(t, local, "tree/file", "ok")
			makeSyncLink(t, target, filepath.Join(local, "tree/link"))
			f := newSyncFixture(t, remote)
			for _, transport := range []string{"tar", "rsync"} {
				if err := PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: transport}); err == nil || !strings.Contains(err.Error(), "link") {
					t.Fatalf("push %s: %v", transport, err)
				}
			}
			putSync(t, remote, "tree/file", "ok")
			makeSyncLink(t, target, filepath.Join(remote, "tree/link"))
			if err := FetchPaths(f.ctx, f, t.TempDir(), []string{"tree"}); err == nil || !strings.Contains(err.Error(), "link") {
				t.Fatalf("fetch: %v", err)
			}
		})
	}
}

// Windows stores relative targets with backslashes; the wire form is slashed,
// and a link may precede its in-tree target in walk order.
func TestSyncAndFetchKeepNestedRelativeLinks(t *testing.T) {
	local, remote, back := t.TempDir(), t.TempDir(), t.TempDir()
	putSync(t, local, "tree/nested/tool", "bin")
	makeSyncLink(t, "nested/tool", filepath.Join(local, "tree/link"))
	f := newSyncFixture(t, remote)
	if err := PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar"}); err != nil {
		t.Fatal(err)
	}
	if err := FetchPaths(f.ctx, f, back, []string{"tree"}); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{remote, back} {
		target, err := readLink(filepath.Join(root, "tree/link"))
		if err != nil || target != "nested/tool" {
			t.Fatalf("%s link = %q, %v", root, target, err)
		}
		if body, err := os.ReadFile(filepath.Join(root, "tree/link")); err != nil || string(body) != "bin" {
			t.Fatalf("%s link body = %q, %v", root, body, err)
		}
	}
}

func TestSyncReceiverRejectsExistingSymlinkParent(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	makeSyncLink(t, outside, filepath.Join(root, "link"))
	b := craftedTar(t, &tar.Header{Name: "link/file", Typeflag: tar.TypeReg, Size: 1})
	if err := applyTar(context.Background(), root, bytes.NewReader(b), "", nil, nil); err == nil {
		t.Fatal("wrote through symlink parent")
	}
	if _, err := os.Stat(filepath.Join(outside, "file")); !os.IsNotExist(err) {
		t.Fatal("outside file modified")
	}
}

func TestSyncManifestRejectsOversizedRecord(t *testing.T) {
	var b bytes.Buffer
	mustSync(t, binary.Write(&b, binary.BigEndian, uint32(MaxFramePayload+1)))
	if _, err := readMessage(&b); err == nil {
		t.Fatal("oversized manifest record accepted")
	}
}

func TestSyncOpenAndControllerRejectUnsafePaths(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "tree/file", "body")
	for _, p := range []string{"/absolute", "../escape", "C:/drive", "con.txt", "trailing.", "a\\b"} {
		t.Run(p, func(t *testing.T) {
			f := newSyncFixture(t, remote)
			for _, kind := range []string{"tar_push", "tar_pull", "rsync"} {
				if _, err := f.Open(f.ctx, kind, nil, p); err == nil {
					t.Fatalf("worker accepted %q for %s", p, kind)
				}
			}
			for _, transport := range []string{"tar", "rsync"} {
				if err := PushSync(f.ctx, f, SyncOptions{LocalRoot: local, Dirs: []string{p}, Transport: transport}); err == nil {
					t.Fatalf("controller accepted sync %q", p)
				}
			}
			if err := FetchPaths(f.ctx, f, local, []string{p}); err == nil {
				t.Fatalf("controller accepted fetch %q", p)
			}
		})
	}
}

func TestSyncReceiverRejectsLinkChainAndFetchConflict(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	makeSyncLink(t, outside, filepath.Join(root, "redirect"))
	b := craftedTar(t, &tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "redirect/missing"})
	if err := applyTar(context.Background(), root, bytes.NewReader(b), "", nil, nil); err == nil {
		t.Fatal("accepted link through escaping existing symlink")
	}
	putSync(t, root, "dir/keep", "keep")
	b = craftedTar(t, &tar.Header{Name: "dir", Typeflag: tar.TypeReg, Size: 1})
	if err := applyTar(context.Background(), root, bytes.NewReader(b), "dir", nil, nil); err == nil {
		t.Fatal("fetch deleted a directory to replace it with a file")
	}
	if got, err := os.ReadFile(filepath.Join(root, "dir/keep")); err != nil || string(got) != "keep" {
		t.Fatalf("fetch conflict changed local file: %q %v", got, err)
	}
}

func TestSyncTarSameSizeChangedContentAndModeOnly(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, local, "tree/file", "aaaa")
	f := newSyncFixture(t, remote)
	opts := SyncOptions{LocalRoot: local, Dirs: []string{"tree"}, Transport: "tar"}
	mustSync(t, PushSync(f.ctx, f, opts))
	f.record.take()
	putSync(t, local, "tree/file", "bbbb")
	stamp := time.Unix(1700000100, 0)
	mustSync(t, os.Chtimes(filepath.Join(local, "tree/file"), stamp, stamp))
	mustSync(t, PushSync(f.ctx, f, opts))
	if content := tarContent(t, f.record.take()); len(content) != 1 || content["file"] != 4 {
		t.Fatalf("same-size changed content=%v", content)
	}
	mustSync(t, os.Chmod(filepath.Join(local, "tree/file"), 0444))
	mustSync(t, PushSync(f.ctx, f, opts))
	if content := tarContent(t, f.record.take()); len(content) != 0 {
		t.Fatalf("mode-only content=%v", content)
	}
}

func TestFetchDestination(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, remote, "build/file", "new")
	f := newSyncFixture(t, remote)
	status := FetchPathsStatusTo(f.ctx, f, local, []string{"build/file"}, "copies/nested")
	if status.Error != "" || status.Dest != "copies/nested" {
		t.Fatalf("%+v", status)
	}
	got, err := os.ReadFile(filepath.Join(local, "copies/nested/build/file"))
	mustSync(t, err)
	if string(got) != "new" {
		t.Fatalf("%q", got)
	}
	if _, err := os.Stat(filepath.Join(local, "build")); !os.IsNotExist(err) {
		t.Fatalf("original path changed: %v", err)
	}
	for _, dest := range []string{"../escape", "/absolute", `C:ad`} {
		if s := FetchPathsStatusTo(f.ctx, f, local, []string{"build/file"}, dest); s.Error == "" {
			t.Fatalf("accepted %q", dest)
		}
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(local, "link")); err != nil {
		t.Skip(err)
	}
	for _, dest := range []string{"link", "link/nested"} {
		if s := FetchPathsStatusTo(f.ctx, f, local, []string{"build/file"}, dest); s.Error == "" {
			t.Fatalf("accepted symlink %q", dest)
		}
	}
	mustSync(t, os.Symlink(outside, filepath.Join(local, "copies/nested/build/link")))
	putSync(t, remote, "build/link/file", "escape")
	if s := FetchPathsStatusTo(f.ctx, f, local, []string{"build/link/file"}, "copies/nested"); s.Error == "" {
		t.Fatal("accepted inner symlink")
	}
}

func TestFetchDestRootForms(t *testing.T) {
	for dest, want := range map[string]string{
		".":             "",
		"./":            "",
		"copies":        "copies",
		"copies/nested": "copies/nested",
		"a/..":          "a/..",
		"..":            "..",
		"/.":            "/.",
		`\.`:            `\.`,
	} {
		if got := NormalizeFetchDest(dest); got != want {
			t.Fatalf("NormalizeFetchDest(%q) = %q, want %q", dest, got, want)
		}
	}
	for _, dest := range []string{".", "./"} {
		if err := ValidateFetchDest("builder", []string{"out"}, dest); err != nil {
			t.Fatalf("ValidateFetchDest(%q): %v", dest, err)
		}
	}
	for _, dest := range []string{"..", "a/..", "/.", `\.`, "./../x"} {
		if err := ValidateFetchDest("builder", []string{"out"}, dest); err == nil {
			t.Fatalf("accepted %q", dest)
		}
	}
	if err := ValidateFetchDest("", nil, "."); err == nil || !strings.Contains(err.Error(), "requires") {
		t.Fatalf("dot without profile: %v", err)
	}
	if err := ValidateFetchDest("builder", nil, "."); err == nil || !strings.Contains(err.Error(), "requires") {
		t.Fatalf("dot without fetch paths: %v", err)
	}
}

func TestFetchDestinationRootExtracts(t *testing.T) {
	local, remote := t.TempDir(), t.TempDir()
	putSync(t, remote, "build/file", "new")
	f := newSyncFixture(t, remote)
	for _, dest := range []string{".", "./"} {
		status := FetchPathsStatusTo(f.ctx, f, local, []string{"build/file"}, dest)
		if status.Error != "" || status.Dest != "" {
			t.Fatalf("%q: %+v", dest, status)
		}
		got, err := os.ReadFile(filepath.Join(local, "build/file"))
		if err != nil || string(got) != "new" {
			t.Fatalf("%q: %q %v", dest, got, err)
		}
	}
}
