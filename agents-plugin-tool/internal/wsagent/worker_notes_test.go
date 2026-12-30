package wsagent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsnote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestComposeInstructionsWorkerNotesPlacementAndProfiles(t *testing.T) {
	t.Parallel()
	block := strings.Join([]string{
		"# Worker Notes",
		"Binding operating rules exposed to spawned workers. An agent you spawn receives this block too.",
		"- [machine] rule.a: always run remotely",
	}, "\n")

	t.Run("placed between profile instructions and ws key line", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "profile.md"), []byte("Profile instructions.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		p := Profile{
			Instructions: "profile.md",
			WSTools:      []string{"git.status"},
		}
		rec := Record{
			Profile: "worker",
			Root:    root,
			WSKey:   "child-ws-key",
			Parent:  &ParentRef{Kind: ParentLead, ReplyID: "parentreply"},
		}
		path, err := composeInstructions(t.TempDir(), rec, p, PermissionWorkdirWrite, "Spawn system prompt.", block, "")
		if err != nil {
			t.Fatalf("composeInstructions: %v", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		sysIdx := strings.Index(text, "Spawn system prompt.")
		profIdx := strings.Index(text, "Profile instructions.")
		notesIdx := strings.Index(text, "# Worker Notes\nBinding operating rules exposed to spawned workers. An agent you spawn receives this block too.\n- [machine] rule.a: always run remotely")
		keyIdx := strings.Index(text, "Your ws session key is `child-ws-key`.")
		if sysIdx < 0 || profIdx < 0 || notesIdx < 0 || keyIdx < 0 {
			t.Fatalf("missing expected sections in:\n%s", text)
		}
		if !(sysIdx < profIdx && profIdx < notesIdx && notesIdx < keyIdx) {
			t.Fatalf("wrong section order (sys=%d prof=%d notes=%d key=%d):\n%s", sysIdx, profIdx, notesIdx, keyIdx, text)
		}
	})

	t.Run("injected for profile without ws tools", func(t *testing.T) {
		path, err := composeInstructions(t.TempDir(), Record{Profile: "plain"}, Profile{}, PermissionWorkdirWrite, "", block, "")
		if err != nil {
			t.Fatalf("composeInstructions: %v", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(raw)); got != block {
			t.Fatalf("instructions =\n%s\nwant:\n%s", got, block)
		}
	})

	t.Run("empty block leaves file unchanged and creates no file when otherwise empty", func(t *testing.T) {
		emptyDir := t.TempDir()
		path, err := composeInstructions(emptyDir, Record{Profile: "plain"}, Profile{}, PermissionWorkdirWrite, "", "", "")
		if err != nil {
			t.Fatalf("composeInstructions: %v", err)
		}
		if path != "" {
			t.Fatalf("path = %q, want empty when nothing to append", path)
		}

		p := Profile{WSTools: []string{"git.status"}}
		rec := Record{Profile: "worker", Root: t.TempDir(), WSKey: "k"}
		pathA, err := composeInstructions(t.TempDir(), rec, p, PermissionWorkdirWrite, "System.", "", "")
		if err != nil {
			t.Fatal(err)
		}
		pathB, err := composeInstructions(t.TempDir(), rec, p, PermissionWorkdirWrite, "System.", "   \n  ", "")
		if err != nil {
			t.Fatal(err)
		}
		rawA, _ := os.ReadFile(pathA)
		rawB, _ := os.ReadFile(pathB)
		if !bytes.Equal(rawA, rawB) {
			t.Fatalf("whitespace workerNotes changed file:\nA:\n%s\nB:\n%s", rawA, rawB)
		}
	})
}

func TestSpawnPassesChildRootToWorkerNotesHookAndDegrades(t *testing.T) {
	configHome := t.TempDir()
	cacheHome := t.TempDir()
	cfg := wsconfig.Options{ConfigHome: configHome}
	state := wsstate.Options{CacheHome: cacheHome}

	h := newHarness(t, map[string]string{"chat": chatProfile})
	var logBuf bytes.Buffer
	var logMu sync.Mutex
	safeLog := &workerNotesLogWriter{mu: &logMu, buf: &logBuf}

	cache := wsnote.NewCache()
	paths, err := wsnote.ReadPaths(h.root, cfg, state)
	if err != nil {
		t.Fatalf("ReadPaths: %v", err)
	}
	if _, err := wsnote.Write(paths[wsnote.LayerMachine], []wsnote.Record{
		{Key: "m.rule", Value: "remote-only", Priority: 5, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
		{Key: "m.private", Value: "lead-only", Priority: 9, WrittenAt: "2026-12-01T00:00:00Z"},
		{Key: "m.muted", Value: "muted-rule", Priority: 8, WrittenAt: "2026-12-01T00:00:00Z", ExposeToWorkers: true},
	}, cache); err != nil {
		t.Fatalf("Write machine: %v", err)
	}
	if err := wsnote.SetVisible(paths[wsnote.LayerMachine], []string{"m.muted"}, false, cache); err != nil {
		t.Fatalf("SetVisible: %v", err)
	}

	var gotRoots []string
	var rootsMu sync.Mutex
	var injectErr error
	h.config.Log = safeLog
	h.config.WorkerNotes = func(root, prepareMode string) (string, error) {
		rootsMu.Lock()
		gotRoots = append(gotRoots, root)
		err := injectErr
		rootsMu.Unlock()
		block, blockErr := wsnote.WorkerNotesBlock(cache, root, cfg, state, prepareMode == "enforce")
		if err != nil {
			return block, err
		}
		return block, blockErr
	}
	h.runner.Close()
	h.start()

	// Normal spawn: hook receives child's Root, exposed note is present, unflagged/muted absent.
	h.spawn("hello", leadParent)
	spec0 := h.backend.waitProcStart(t, 0)
	raw0, err := os.ReadFile(spec0.Instructions)
	if err != nil {
		t.Fatalf("read instructions: %v", err)
	}
	text0 := string(raw0)
	for _, want := range []string{
		"# Worker Notes\nBinding operating rules exposed to spawned workers. An agent you spawn receives this block too.",
		"- [machine] m.rule: remote-only",
	} {
		if !strings.Contains(text0, want) {
			t.Fatalf("instructions missing %q:\n%s", want, text0)
		}
	}
	for _, absent := range []string{"m.private", "lead-only", "m.muted", "muted-rule"} {
		if strings.Contains(text0, absent) {
			t.Fatalf("instructions leaked %q:\n%s", absent, text0)
		}
	}
	rootsMu.Lock()
	if len(gotRoots) != 1 || gotRoots[0] != h.root {
		t.Fatalf("hook roots = %v, want [%q]", gotRoots, h.root)
	}
	injectErr = errors.New("partial store failure")
	rootsMu.Unlock()

	// Hook error degrades cleanly: spawn succeeds, error is logged, partial block still lands.
	h.spawn("degraded", leadParent)
	spec1 := h.backend.waitProcStart(t, 1)
	raw1, err := os.ReadFile(spec1.Instructions)
	if err != nil {
		t.Fatalf("read degraded instructions: %v", err)
	}
	if !strings.Contains(string(raw1), "- [machine] m.rule: remote-only") {
		t.Fatalf("degraded spawn dropped surviving worker notes:\n%s", raw1)
	}
	logMu.Lock()
	logged := logBuf.String()
	logMu.Unlock()
	if !strings.Contains(logged, "partial store failure") {
		t.Fatalf("degraded worker notes error was not logged: %q", logged)
	}

	// Empty rec.Root resolves machine notes only with no error via conv.workerNotes.
	rootsMu.Lock()
	injectErr = nil
	rootsMu.Unlock()
	c := &conv{r: h.runner}
	emptyRootText := c.workerNotes(Record{ReplyID: "emptyroot", Root: ""}, "")
	if !strings.Contains(emptyRootText, "- [machine] m.rule: remote-only") {
		t.Fatalf("conv.workerNotes(empty root) = %q, want machine note", emptyRootText)
	}
}

type workerNotesLogWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *workerNotesLogWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}
