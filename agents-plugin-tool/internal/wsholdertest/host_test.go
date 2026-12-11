package wsholdertest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestHarnessHasNoProductionImporters(t *testing.T) {
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(root, "internal", "wsholdertest")
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == own || d.Name() == "testdata" || d.Name() == "vendor" || d.Name() == "node_modules" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, im := range f.Imports {
			if im.Path.Value == `"github.com/kang-sw/devenv/internal/wsholdertest"` {
				t.Errorf("production source imports historical harness: %s", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type capture struct {
	mu   sync.Mutex
	data []byte
}

func (s *capture) HolderEvent(_ string, e wsholder.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = append(s.data, e.Data...)
}
func (s *capture) output() string { s.mu.Lock(); defer s.mu.Unlock(); return string(s.data) }

func TestHistoricalHostLaunchAndDrain(t *testing.T) {
	python, _, err := wsext.ResolvePython(runtime.GOOS, os.Getenv, exec.LookPath)
	if err != nil {
		t.Skip("historical fixture requires python3")
	}
	dir := filepath.Join(t.TempDir(), wsholder.DirName)
	sink := new(capture)
	h := New(wsholder.Options{Dir: dir, Python: python, Sink: sink, AuditChannel: true})
	t.Cleanup(func() { h.StopAll(); h.Close() })
	if id, err := h.Manager.Launch(nil); err != wsholder.ErrLegacyLaunchDisabled || id != "" {
		t.Fatalf("composed production manager admitted: %q %v", id, err)
	}
	id, err := h.LaunchWith(wsholder.LaunchSpec{Session: json.RawMessage(`{"kind":"exec"}`)})
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, id, "descriptor.json"))
	if err != nil {
		t.Fatal(err)
	}
	child, err := h.Spawn(id, wsholder.SpawnSpec{Argv: []string{python, "-u", "-c", "import sys; print('ready',flush=True); print(sys.stdin.readline().strip(),flush=True)"}, Mode: "pipe"})
	if err != nil || child.PID <= 0 {
		t.Fatalf("spawn=%+v %v", child, err)
	}
	if err = h.Input(id, []byte("fixture-echo\n"), false); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "historical child exit", func() (bool, string) {
		s, err := h.Status(id)
		return err == nil && s.Child.State == "exited", fmt.Sprintf("%+v %v", s, err)
	})
	wstestutil.Wait(t, "historical output", func() (bool, string) { s := sink.output(); return strings.Contains(s, "fixture-echo"), s })
	if err = h.ReplayFrom(id, 1); err != nil {
		t.Fatal(err)
	}
	if err = h.Replay(id); err != nil {
		t.Fatal(err)
	}
	h.Close()
	reader := wsholder.New(wsholder.Options{Dir: dir})
	defer reader.Close()
	reader.Scan()
	after, err := os.ReadFile(filepath.Join(dir, id, "descriptor.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("descriptor changed on reopen: %v", err)
	}
	if reader.Client(id) == nil {
		t.Fatalf("production drain did not attach: %+v", reader.List())
	}
	if err = reader.Stop(id); err != nil {
		t.Fatal(err)
	}
	for _, op := range []func() error{func() error { return h.Input("missing", nil, false) }, func() error { return h.Replay("missing") }, func() error { return h.Resize("missing", 24, 80) }, func() error { return h.RequestStop("missing") }} {
		if err := op(); err != wsholder.ErrDetached {
			t.Fatalf("unknown ID: %v", err)
		}
	}
}
