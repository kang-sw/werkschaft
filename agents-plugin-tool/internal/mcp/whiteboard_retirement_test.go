package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWhiteboardRetirementClosedSet(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	removed := []string{
		"liveboard/index.html", "liveboard/index.stamp.js",
		"deadboard/index.html", "deadboard/nested/index.stamp.js",
		"wb-mermaid-123456abcdef.js", "deadboard/nested/wb-mermaid-fedcba654321.js",
		"deadboard-0123abcd.html",
	}
	kept := []string{
		"liveboard-0123abcd.html", "notes.html", "deadboard/unrelated.html",
		"deadboard/meta.json", "deadboard/pending.json", "deadboard/committed.json",
		"deadboard/.lock", "deadboard/topics/t/log.jsonl", "deadboard/topics/t/panel.html",
		".gc-marker", "wb-mermaid-custom.js", "deadboard.stamp.js",
	}
	for _, name := range append(append([]string{}, removed...), kept...) {
		mustWrite(t, dir, name, "original "+name)
	}
	host := t.TempDir()
	mustWrite(t, host, "index.html", "host-owned")
	// WalkDir never follows a symlink into a host-owned embed directory.
	if err := os.Symlink(host, filepath.Join(dir, "external")); err != nil {
		t.Logf("symlink fixture unavailable: %v", err)
	}
	live := func() (map[string]bool, bool) { return map[string]bool{"liveboard": true}, true }
	sweepRetiredWhiteboardPages(dir, live)
	sweepRetiredWhiteboardPages(dir, live)
	for _, name := range removed {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("retired artifact %s remains: %v", name, err)
		}
	}
	for _, name := range kept {
		if got := string(readFileForTest(t, filepath.Join(dir, name))); got != "original "+name {
			t.Errorf("changed retained file %s: %q", name, got)
		}
	}
	if got := string(readFileForTest(t, filepath.Join(host, "index.html"))); got != "host-owned" {
		t.Fatal("changed host-owned embed")
	}
	if info, err := os.Stat(filepath.Join(dir, "deadboard", "nested")); err != nil || !info.IsDir() {
		t.Fatal("removed a board directory")
	}
}

func TestWhiteboardRetirementUnknownLivenessKeepsEmbeds(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mustWrite(t, dir, "unknown-abcdef.html", "embed")
	mustWrite(t, dir, "board/index.html", "page")
	sweepRetiredWhiteboardPages(dir, func() (map[string]bool, bool) { return nil, false })
	if got := string(readFileForTest(t, filepath.Join(dir, "unknown-abcdef.html"))); got != "embed" {
		t.Fatal("unknown liveness deleted an embed")
	}
	if _, err := os.Stat(filepath.Join(dir, ".gc-marker")); !os.IsNotExist(err) {
		t.Fatal("sweep wrote a marker")
	}
}

func TestWhiteboardRetirementFirstOpenIsAsyncAndShared(t *testing.T) {
	f := newWhiteboardFixture(t)
	f.update(t, `<wb:topic name="board"><wb:log>retained</wb:log></wb:topic>`)
	entered, release, finished := make(chan struct{}, 4), make(chan struct{}), make(chan struct{}, 4)
	var scans atomic.Int32
	defer func() {
		close(release)
		if scans.Load() > 0 {
			<-finished
		}
	}()
	r := &whiteboardRetirement{sweep: func(dir string, live func() (map[string]bool, bool)) {
		scans.Add(1)
		entered <- struct{}{}
		<-release
		finished <- struct{}{}
	}}
	f.s.sessions.boardRetirement = r
	// Raw diagnostic calls do not own the cleanup.
	raw := NewServer(f.root, "raw")
	defer raw.Close()
	raw.sessions.boardRetirement = r
	if _, err := raw.sessions.readWhiteboard(f.key); err != nil {
		t.Fatal(err)
	}
	if scans.Load() != 0 {
		t.Fatal("raw process scheduled cleanup")
	}
	readDone := make(chan error, 1)
	go func() { _, err := f.s.sessions.readWhiteboard(f.key); readDone <- err }()
	select {
	case err := <-readDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first board open waited for cleanup")
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first board open did not schedule cleanup")
	}
	src := dashboardPageSource(t, nil, f.s.sessions.boards)
	// The daemon reader inherits the environment while a hosted caller supplies
	// that same cache explicitly; both must share one cleanup guard.
	f.s.sessions.cacheHome = os.Getenv("WS_CACHE_HOME")
	src.store.boardRetirement = r
	reg := wsdashboard.Registration{ReplyID: f.replyID(), Project: f.root}
	for i := 0; i < 3; i++ {
		if _, err := f.s.sessions.readWhiteboard(f.key); err != nil {
			t.Fatal(err)
		}
		readPageOK(t, src, reg)
		f.call(t, "todo.add", map[string]any{"key": string(rune('a' + i)), "title": "fresh"})
	}
	if scans.Load() != 1 {
		t.Fatalf("repeated board opens scanned %d times", scans.Load())
	}
	if _, err := os.Stat(filepath.Join(f.dir(), ".gc-marker")); !os.IsNotExist(err) {
		t.Fatal("first open wrote a marker")
	}
}

// A missing or empty session registry is no evidence that a board's session is
// gone: liveness reads unknown, and reading it creates nothing.
func TestWhiteboardLiveReplyIDsNeverCreatesOrTrustsEmptyRegistry(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	store := f.s.sessions
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: store.cacheHome})
	if err != nil {
		t.Fatal(err)
	}
	sessions := filepath.Join(cacheRoot, sessionsDirName)
	if err := os.RemoveAll(cacheRoot); err != nil {
		t.Fatal(err)
	}
	store.sessionsMade.Store("")
	if ids, known := store.liveReplyIDs(); known || ids != nil {
		t.Fatalf("missing registry reads as known: %v %v", ids, known)
	}
	if _, err := os.Stat(sessions); !os.IsNotExist(err) {
		t.Fatalf("liveReplyIDs created the registry: %v", err)
	}
	if err := os.MkdirAll(sessions, 0o755); err != nil {
		t.Fatal(err)
	}
	if ids, known := store.liveReplyIDs(); known || ids != nil {
		t.Fatalf("empty registry reads as known: %v %v", ids, known)
	}
	if err := os.MkdirAll(filepath.Join(sessions, f.key), 0o755); err != nil {
		t.Fatal(err)
	}
	if ids, known := store.liveReplyIDs(); !known || len(ids) != 1 {
		t.Fatalf("registry with a key reads %v %v", ids, known)
	}
}

// A board folder is retired only on proof: with the registry gone the sweep
// removes nothing, however old the board.
func TestWhiteboardArtifactSweepSkipsRetiredBoardsWithoutRegistry(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="board"><wb:log>retained</wb:log></wb:topic>`)
	old := retiredBoardForTest(t, f.dir(), "orphanboard", 90*24*time.Hour)
	cacheRoot, err := wsstate.CacheRoot(wsstate.Options{CacheHome: f.s.sessions.cacheHome})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(cacheRoot, sessionsDirName)); err != nil {
		t.Fatal(err)
	}
	f.s.sessions.sessionsMade.Store("")
	res := sweepWhiteboardArtifacts(f.dir(), f.s.sessions.liveReplyIDs, whiteboardSweepGuard{}, nil, t.Logf)
	if res.RetiredBoards != 0 {
		t.Fatalf("removed %d boards without a session registry", res.RetiredBoards)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatalf("board removed without proof its session is gone: %v", err)
	}
}

// Removal is serialized with board admission: a held folder is skipped, and a
// board opened while a removal runs waits for it instead of racing it.
func TestWhiteboardStoresTrySweepDirSerializesAdmission(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	stores := NewWhiteboardStores(filepath.Join(t.TempDir(), "dashboard"), nil)
	defer stores.Close()
	dir := stores.boardDirForKey("somekey")

	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var workers sync.WaitGroup
	defer workers.Wait()
	defer unblock()
	done := make(chan error, 1)
	workers.Add(1)
	go func() {
		defer workers.Done()
		ran, err := stores.trySweepDir(dir, func() error {
			close(entered)
			<-release
			return nil
		})
		if !ran && err == nil {
			err = os.ErrInvalid
		}
		done <- err
	}()
	wstestutil.WaitSignal(t, "removal holds the board folder", entered)
	if !stores.holdsDir(dir) {
		t.Fatal("a removal in progress is not reported as held")
	}
	if ran, _ := stores.trySweepDir(dir, func() error { t.Error("second removal ran"); return nil }); ran {
		t.Fatal("a concurrent removal on the same folder was admitted")
	}
	admitted := make(chan struct{})
	workers.Add(1)
	go func() {
		defer workers.Done()
		if err := stores.useDirectory(dir, root, "somekey", nil, false, func(*whiteboardSlot) error {
			select {
			case <-release:
			default:
				t.Error("a board was admitted during removal")
			}
			close(admitted)
			return nil
		}); err != nil {
			t.Error(err)
		}
	}()
	// useDirectory counts its user before blocking on the sweep's slot lock.
	wstestutil.Wait(t, "board admission queued behind removal", func() (bool, string) {
		stores.mu.Lock()
		defer stores.mu.Unlock()
		slot := stores.slots[dir]
		return slot != nil && slot.users == 2, "waiting for both slot users"
	})
	unblock()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "admission resumes after removal", admitted)
}

func ageTreeForTest(t *testing.T, path string, age time.Duration) {
	t.Helper()
	at := time.Now().Add(-age)
	var paths []string
	if err := filepath.WalkDir(path, func(p string, _ os.DirEntry, err error) error {
		if err == nil {
			paths = append(paths, p)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Children first so a directory keeps the age after its entries are touched.
	for i := len(paths) - 1; i >= 0; i-- {
		if err := os.Chtimes(paths[i], at, at); err != nil {
			t.Fatal(err)
		}
	}
}

func retiredBoardForTest(t *testing.T, dir, name string, age time.Duration) string {
	t.Helper()
	board := filepath.Join(dir, name)
	mustWrite(t, board, ".board.sqlite", "db")
	mustWrite(t, board, "pending.json", `{"schema_version":3}`)
	mustWrite(t, board, "t1/topic.json", "{}")
	ageTreeForTest(t, board, age)
	return board
}

func TestWhiteboardArtifactSweepRunsOnceInBackground(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, `<wb:topic name="board"><wb:log>retained</wb:log></wb:topic>`)
	dir := f.dir()
	const old = 60 * 24 * time.Hour
	// Retired session board, aged backups and a non-board folder.
	retired := retiredBoardForTest(t, dir, "retiredone", old)
	retiredLate := filepath.Join(dir, "retiredtwo")
	for _, name := range []string{"ghost.bak-1", "ghost.bak-2", "ghost.bak-3", "ghost.backup-4"} {
		mustWrite(t, dir, name+"/meta.json", "{}")
		ageTreeForTest(t, filepath.Join(dir, name), old)
	}
	mustWrite(t, dir, "shots/a.png", "png")
	ageTreeForTest(t, filepath.Join(dir, "shots"), old)
	// The live session's own board folder is never swept, however stale.
	ageTreeForTest(t, f.pageDir(), old)

	r := &whiteboardRetirement{logf: t.Logf}
	f.s.sessions.boardRetirement = r
	if _, err := f.s.sessions.readWhiteboard(f.key); err != nil {
		t.Fatal(err)
	}
	// The sweep is asynchronous: wait for it rather than for the read.
	gone := func(path string) func() (bool, string) {
		return func() (bool, string) {
			_, err := os.Stat(path)
			return os.IsNotExist(err), path + " still exists"
		}
	}
	wstestutil.Wait(t, "retired board removal", gone(retired))
	wstestutil.Wait(t, "backup removal", gone(filepath.Join(dir, "ghost.bak-1")))
	for name, want := range map[string]bool{
		"ghost.bak-1": false, "ghost.bak-2": false, "ghost.bak-3": false, "ghost.backup-4": false,
		"shots": true, filepath.Base(f.pageDir()): true,
	} {
		_, err := os.Stat(filepath.Join(dir, name))
		if (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", name, err == nil, want)
		}
	}
	if got := string(readFileForTest(t, filepath.Join(dir, "shots", "a.png"))); got != "png" {
		t.Fatal("changed a non-board folder")
	}

	// Later interactive calls schedule no further sweep: a newly aged board stays.
	retiredBoardForTest(t, dir, "retiredtwo", old)
	for i := 0; i < 3; i++ {
		if _, err := f.s.sessions.readWhiteboard(f.key); err != nil {
			t.Fatal(err)
		}
		f.call(t, "todo.add", map[string]any{"key": string(rune('a' + i)), "title": "fresh"})
	}
	// Causal barrier: wait joins every sweep launched so far, so a second
	// sweep the calls scheduled would have finished before the stat.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if n := r.wait(ctx); n != 0 {
		t.Fatalf("sweeps still running = %d", n)
	}
	if _, err := os.Stat(retiredLate); err != nil {
		t.Fatalf("interactive calls ran a second artifact sweep: %v", err)
	}
}

func TestWhiteboardFullResultUsesConstructionOwnership(t *testing.T) {
	for _, tc := range []struct {
		name   string
		served bool
		want   string
	}{
		{"daemon-before-registration", false, "page not yet served"},
		{"daemon-served", true, "http://127.0.0.1:12345/s/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWhiteboardFixture(t)
			s := newTestBoardOwner(t, f.root, "test")
			s.sessionHarness = "claude"
			f.s = s
			if s.live.host != nil {
				t.Fatal("fixture must cover dashboard not bound")
			}
			if tc.served {
				s.dashboard.sessions = map[string]*dashboardSession{f.key: {replyID: f.replyID(), hosted: true, servedPort: 12345}}
			}
			text := f.update(t, `<wb:topic name="result"><wb:log>committed once</wb:log></wb:topic>`)
			want := tc.want
			if tc.served {
				want += f.replyID()
			}
			if resultLine(t, text, "full: ") != want || strings.Count(text, "full: ") != 1 {
				t.Fatalf("wrong full result: %s", text)
			}
			servedReplyID := ""
			if tc.served {
				servedReplyID = f.replyID()
			}
			if hasRetiredWhiteboardHint(text, servedReplyID) {
				t.Fatal(text)
			}
			rec, err := s.sessions.readWhiteboard(f.key)
			if err != nil || rec.Whiteboard == nil || rec.Whiteboard.Seq != 1 || rec.Whiteboard.EntrySeq != 2 {
				t.Fatalf("update must commit one sequence containing the log and default topic-state event: %+v, %v", rec.Whiteboard, err)
			}
			for _, name := range []string{"index.html", "index.stamp.js"} {
				if _, err := os.Stat(filepath.Join(f.pageDir(), name)); !os.IsNotExist(err) {
					t.Fatal("created page output", name)
				}
			}
		})
	}
}

// hasRetiredWhiteboardHint reports whether whiteboard.update output carries a
// retired daemon-start hint or disk-page path, ignoring only the valid served
// session URL segment (/s/<servedReplyID>) whose random 4-word reply ID can
// legitimately contain the substring "start" (e.g. "starting", "restart").
func hasRetiredWhiteboardHint(text, servedReplyID string) bool {
	if servedReplyID != "" {
		suffix := "/s/" + servedReplyID
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			for _, scheme := range []string{"full: http://", "full: https://"} {
				if strings.HasPrefix(line, scheme) && strings.HasSuffix(line, suffix) {
					host := strings.TrimSuffix(strings.TrimPrefix(line, scheme), suffix)
					if host != "" && !strings.ContainsAny(host, " \t/") {
						lines[i] = scheme + host + "/s/<reply-id>"
						break
					}
				}
			}
		}
		text = strings.Join(lines, "\n")
	}
	return strings.Contains(text, "start") || strings.Contains(text, "index.html")
}

func TestWhiteboardRetiredHintCheckAllowsStartInServedReplyID(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		text          string
		servedReplyID string
		want          bool
	}{
		{
			name:          "served reply id containing starting",
			text:          "full: http://127.0.0.1:12345/s/footballstartingderangedstiffness\ntopic added: result (state: discussing, default)\ninfo: applied to the whiteboard; the user sees this content there.\n",
			servedReplyID: "footballstartingderangedstiffness",
			want:          false,
		},
		{
			name:          "served reply id containing restart",
			text:          "full: http://127.0.0.1:12345/s/alpharestartbetagamma\ninfo: applied to the whiteboard.\n",
			servedReplyID: "alpharestartbetagamma",
			want:          false,
		},
		{
			name:          "served reply id containing startle",
			text:          "full: http://127.0.0.1:12345/s/startlefoxquickstone\ninfo: applied to the whiteboard.\n",
			servedReplyID: "startlefoxquickstone",
			want:          false,
		},
		{
			name:          "retired daemon-start hint alongside valid served url",
			text:          "full: http://127.0.0.1:12345/s/footballstartingderangedstiffness\nwarning: run ws-mcp daemon-start\n",
			servedReplyID: "footballstartingderangedstiffness",
			want:          true,
		},
		{
			name:          "retired whiteboard.start hint",
			text:          "full: page not yet served\nhint: call whiteboard.start\n",
			servedReplyID: "",
			want:          true,
		},
		{
			name:          "retired start hint when unserved",
			text:          "full: start the dashboard daemon\n",
			servedReplyID: "",
			want:          true,
		},
		{
			name:          "retired index.html path",
			text:          "full: ai-docs/whiteboards/footballstartingderangedstiffness/index.html\n",
			servedReplyID: "footballstartingderangedstiffness",
			want:          true,
		},
		{
			name:          "extra start suffix on full line",
			text:          "full: http://127.0.0.1:12345/s/footballstartingderangedstiffness; start daemon\n",
			servedReplyID: "footballstartingderangedstiffness",
			want:          true,
		},
		{
			name:          "start in prefix path before /s/",
			text:          "full: http://127.0.0.1:12345/start/s/footballstartingderangedstiffness\n",
			servedReplyID: "footballstartingderangedstiffness",
			want:          true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasRetiredWhiteboardHint(tc.text, tc.servedReplyID); got != tc.want {
				t.Fatalf("hasRetiredWhiteboardHint(%q, %q) = %v, want %v", tc.text, tc.servedReplyID, got, tc.want)
			}
		})
	}
}

// Connections can use a different session cache; only the board owner's cache
// establishes liveness for either the cache sweep or legacy retirement.
func TestWhiteboardRetirementUsesDaemonLivenessForBothRoots(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	legacyDir := filepath.Dir(legacyWhiteboardBoardDir(f.root, f.replyID()))
	mustWrite(t, legacyDir, "index.html", "retired")
	type scan struct {
		dir   string
		live  map[string]bool
		known bool
	}
	scanned := make(chan scan, 4)
	r := &whiteboardRetirement{sweep: func(dir string, live func() (map[string]bool, bool)) {
		ids, known := live()
		scanned <- scan{dir, ids, known}
	}}
	connection := &sessionStore{boards: f.s.sessions.boards, cacheHome: t.TempDir(), boardRetirement: r}
	connection.retireWhiteboardPages(f.root)
	connection.retireWhiteboardPages(f.root)
	connection.retireWhiteboardPages(t.TempDir()) // no legacy directory
	wstestutil.Wait(t, "both sweeps complete", func() (bool, string) { return len(scanned) == 2, "waiting for cache and legacy sweeps" })
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		got := <-scanned
		if !got.known || !got.live[f.replyID()] {
			t.Fatalf("sweep used connection liveness: %+v", got)
		}
		seen[got.dir] = true
	}
	if !seen[f.dir()] || !seen[legacyDir] {
		t.Fatalf("swept wrong roots: %v", seen)
	}
}

func TestWhiteboardRetirementDrainOrderingAndDedup(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	entered, barrier := make(chan struct{}), make(chan struct{})
	var release sync.Once
	var calls atomic.Int32
	var returned atomic.Bool
	r := &whiteboardRetirement{sweep: func(string, func() (map[string]bool, bool)) {
		calls.Add(1)
		close(entered)
		<-barrier
		returned.Store(true)
	}}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	defer func() {
		release.Do(func() { close(barrier) })
		if n := r.wait(ctx); n != 0 {
			t.Errorf("cleanup pending = %d", n)
		}
	}()
	live := func() (map[string]bool, bool) { return nil, false }
	r.afterOpen(dir, "", "", live, whiteboardSweepGuard{})
	wstestutil.WaitSignal(t, "sweep entered", entered)
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if n := r.wait(cancelled); n != 1 {
		t.Fatalf("pending = %d", n)
	}
	release.Do(func() { close(barrier) })
	if n := r.wait(ctx); n != 0 {
		t.Fatalf("joined pending = %d", n)
	}
	if !returned.Load() {
		t.Fatal("wait returned before sweep returned marker")
	}
	r.afterOpen(dir, "", "", live, whiteboardSweepGuard{})
	if n := r.wait(ctx); n != 0 || calls.Load() != 1 {
		t.Fatalf("dedup: pending=%d calls=%d", n, calls.Load())
	}
}
