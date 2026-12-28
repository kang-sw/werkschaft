//go:build linux

package wscodeindex

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// openTrace records every open and read of the files it watches, by any
// process.
type openTrace struct {
	t     *testing.T
	fd    int
	names map[int32]string
}

func newOpenTrace(t *testing.T, root string, names ...string) *openTrace {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatalf("inotify: %v", err)
	}
	t.Cleanup(func() { unix.Close(fd) })
	tr := &openTrace{t: t, fd: fd, names: map[int32]string{}}
	for _, name := range names {
		wd, err := unix.InotifyAddWatch(fd, filepath.Join(root, filepath.FromSlash(name)), unix.IN_OPEN|unix.IN_ACCESS)
		if err != nil {
			t.Fatalf("watch %s: %v", name, err)
		}
		tr.names[int32(wd)] = name
	}
	return tr
}

// drain returns the files touched since the last drain. The kernel queues an
// event before the open or read returns, so once git has exited all of its
// events are here and an empty queue proves that it touched nothing.
func (tr *openTrace) drain() map[string]bool {
	tr.t.Helper()
	touched := map[string]bool{}
	buf := make([]byte, 64<<10)
	for {
		n, err := unix.Read(tr.fd, buf)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) {
			return touched
		}
		if err != nil || n < unix.SizeofInotifyEvent {
			tr.t.Fatalf("read inotify: %d bytes, %v", n, err)
		}
		for b := buf[:n]; len(b) > 0; {
			wd := int32(binary.NativeEndian.Uint32(b))
			mask := binary.NativeEndian.Uint32(b[4:])
			name, ok := tr.names[wd]
			if !ok || mask&(unix.IN_OPEN|unix.IN_ACCESS) == 0 {
				tr.t.Fatalf("unexpected inotify event: watch %d, mask %#x", wd, mask)
			}
			touched[name] = true
			b = b[unix.SizeofInotifyEvent+int(binary.NativeEndian.Uint32(b[12:])):]
		}
	}
}

// git grep -I opens a binary file to find its NUL byte and then does not list
// it, so missing rows would not show that the exclusion saved the open. This
// watches the opens themselves.
func TestTextGrepBinaryNeverOpened(t *testing.T) {
	const body = "TgCall\x00\x01"
	repo := newGitRepo(t, map[string]string{
		"a.go": "package p\n\nfunc f() { TgCall() }\n", "lib/big.dll": body, "lib/BIG.PDB": body, "lib/raw.dat": body,
	})
	repo.write("lib/new.exe", body)
	binaries := []string{"lib/big.dll", "lib/BIG.PDB", "lib/new.exe"}
	tr := newOpenTrace(t, repo.root, append([]string{"a.go", "lib/raw.dat"}, binaries...)...)

	check := func(what string, want ...string) {
		t.Helper()
		touched := tr.drain()
		for _, name := range want {
			if !touched[name] {
				t.Errorf("%s: no open of %s was seen", what, name)
			}
			delete(touched, name)
		}
		if len(touched) != 0 {
			t.Errorf("%s: also opened %v", what, touched)
		}
	}

	// The listing alone, so that every open is git's own. raw.dat is a binary
	// whose name is not excluded: -I opens it and does not list it.
	tp, err := compileText(Query{Pattern: "TgCall"})
	if err != nil {
		t.Fatal(err)
	}
	list := func(q Query) {
		t.Helper()
		var listed int64
		err := runTextGrep(context.Background(), repo.root, repo.env, tp, true, q, func(r io.Reader) error {
			n, err := io.Copy(io.Discard, r)
			listed += n
			return err
		}, func() bool { return listed > 0 })
		if err != nil {
			t.Fatal(err)
		}
	}
	check("before any search")
	list(Query{})
	check("worktree listing", "a.go", "lib/raw.dat")
	list(Query{Scope: "lib"})
	check("directory listing", "lib/raw.dat")
	// Positive control: without the exclusion git does open each of them.
	for _, name := range binaries {
		list(Query{Scope: name, ScopeFile: true})
		check(name+" by name", name)
	}

	searchTextT(t, textOpts(repo), Query{Pattern: "TgCall", Limit: 10}, true)
	check("SearchText", "a.go", "lib/raw.dat")
	h := newUsageHarness(t, "go")
	h.usage(h.usageOpts(repo), Query{Pattern: "TgCall", Kinds: []string{KindPossibleCall}, Limit: 10})
	check("SearchUsage", "a.go", "lib/raw.dat")
}
