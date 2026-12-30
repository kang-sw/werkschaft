package wsdashboard

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// cardOpenFixture is a daemon whose livesession is an open hosted lead. Its
// project is also the user's home, so credential folders lie inside the root.
type cardOpenFixture struct {
	*pageFixture
	host *stubAgentMetaHost
	log  *syncBuffer
	// root is the project's resolved spelling, away a folder outside it.
	root, away string
}

func startCardOpenFixture(t *testing.T, options ...func(*DaemonOptions)) *cardOpenFixture {
	t.Helper()
	clearCredentialEnv(t)
	f := &cardOpenFixture{log: &syncBuffer{}, host: &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{
		"livesession":  {ReplyID: "livesession", Lead: true},
		"boardsession": {ReplyID: "boardsession", Lead: true},
	}}}
	f.pageFixture = startPageFixture(t, append([]func(*DaemonOptions){func(o *DaemonOptions) {
		o.Agents, o.Log = f.host, f.log
	}}, options...)...)
	f.seed(t)
	return f
}

func clearCredentialEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"GH_CONFIG_DIR", "XDG_CONFIG_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "KUBECONFIG", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "APPDATA"} {
		t.Setenv(key, "")
	}
}

// seed makes the project the user's home and writes the test files.
func (f *cardOpenFixture) seed(t *testing.T) {
	t.Helper()
	f.away = wstestutil.CanonicalTempDir(t)
	root, err := filepath.EvalSymlinks(f.project)
	if err != nil {
		t.Fatal(err)
	}
	f.root = root
	t.Setenv("HOME", f.root)
	t.Setenv("USERPROFILE", f.root)
	for _, name := range []string{"notes.md", "sub/a.txt", "sub/deep/b.txt", "other/a.txt", ".codex/auth.json", ".ssh/id_ed25519"} {
		writeFile(t, filepath.Join(f.root, filepath.FromSlash(name)), name)
	}
	writeFile(t, filepath.Join(f.away, "secret.txt"), "secret")
	writeFile(t, filepath.Join(f.away, "dir", "secret.txt"), "secret")
}

// cardFiles is the fixture without a daemon, for checks that -short keeps.
func cardFiles(t *testing.T, project string) *cardOpenFixture {
	t.Helper()
	clearCredentialEnv(t)
	f := &cardOpenFixture{pageFixture: &pageFixture{project: project}}
	f.seed(t)
	return f
}

// quiet is a second daemon over the same index. The fixture's background work
// reads its records on other goroutines; nothing but the test reads these, so
// onLookup runs only inside the test's own calls.
func (f *cardOpenFixture) quiet(onLookup func(*stubAgentMetaHost)) *Daemon {
	host := &stubAgentMetaHost{records: map[string]AgentRecordSnapshot{"livesession": {ReplyID: "livesession", Lead: true}}}
	host.onLookup = func(string) { onLookup(host) }
	return &Daemon{index: f.d.index, agents: host}
}

func (f *cardOpenFixture) setRecord(rec AgentRecordSnapshot) {
	f.host.mu.Lock()
	defer f.host.mu.Unlock()
	f.host.records["livesession"] = rec
}

func (f *cardOpenFixture) open(kind CardOpenKind, path string) (CardOpenResult, error) {
	return f.d.OpenSessionCard(context.Background(), CardOpenRequest{ReplyID: "livesession", Kind: kind, Path: path, Focus: true})
}

func (f *cardOpenFixture) mustOpen(t *testing.T, kind CardOpenKind, path string) CardOpenResult {
	t.Helper()
	res, err := f.open(kind, path)
	if err != nil {
		t.Fatalf("open %s %q: %v", kind, path, err)
	}
	return res
}

// inject queues a request that skipped the publish checks.
func (f *cardOpenFixture) inject(t *testing.T, kind CardOpenKind, path string) {
	t.Helper()
	item := &cardOpenItem{kind: kind, path: path}
	if _, _, ok := f.d.cardOpens.publish("livesession", "injected", f.d.cardOpens.closeCount(), item); !ok {
		t.Fatal("inject refused")
	}
}

func (f *cardOpenFixture) queued(replyID string) int {
	f.d.cardOpens.mu.Lock()
	defer f.d.cardOpens.mu.Unlock()
	if s := f.d.cardOpens.sessions[replyID]; s != nil {
		return len(s.pending)
	}
	return 0
}

// cardSink is a page connection in memory.
type cardSink struct {
	events []sseEvent
	// onEvent runs before a write is recorded; its error fails the write.
	onEvent func(sseEvent) error
}

func (s *cardSink) event(name string, data []byte) error {
	ev := sseEvent{name: name, data: string(data)}
	if s.onEvent != nil {
		if err := s.onEvent(ev); err != nil {
			return err
		}
	}
	s.events = append(s.events, ev)
	return nil
}
func (s *cardSink) flush() error          { return nil }
func (s *cardSink) keepAlive() error      { return nil }
func (s *cardSink) gone() <-chan struct{} { return nil }

// page attaches a page that runs the daemon's current assets and writes what
// waits for it to sink.
func (f *cardOpenFixture) page(t *testing.T, sink *cardSink) (*cardOpenStream, bool) {
	t.Helper()
	s := &cardOpenStream{d: f.d, replyID: "livesession", pageID: "page-assets"}
	t.Cleanup(s.close)
	return s, s.assets(sink, wsdevassets.Current(), "page-assets")
}

func cardLink(target, link string) func(*testing.T, *cardOpenFixture) {
	return func(t *testing.T, f *cardOpenFixture) {
		t.Helper()
		target := strings.ReplaceAll(filepath.FromSlash(target), "AWAY", f.away)
		if !filepath.IsAbs(target) {
			target = filepath.Join(f.root, target)
		}
		curlSymlink(t, target, filepath.Join(f.root, filepath.FromSlash(link)))
	}
}

var cardPathRefusals = []struct {
	name  string
	kind  CardOpenKind
	path  string
	setup func(*testing.T, *cardOpenFixture)
	want  error
}{
	{name: "dotdot file", kind: CardOpenPreview, path: "../secret.txt", want: errCardPathOutside},
	{name: "nested dotdot file", kind: CardOpenPreview, path: "sub/../../secret.txt", want: errCardPathOutside},
	{name: "dotdot dir", kind: CardOpenExplorer, path: "..", want: errCardPathOutside},
	{name: "dotdot device name", kind: CardOpenPreview, path: "../CON", want: errCardPathOutside},
	{name: "absolute file outside", kind: CardOpenPreview, path: "AWAY/secret.txt", want: errCardPathOutside},
	{name: "absolute dir outside", kind: CardOpenExplorer, path: "AWAY", want: errCardPathOutside},
	{name: "final symlink to a file outside", kind: CardOpenPreview, path: "link", setup: cardLink("AWAY/secret.txt", "link"), want: errCardPathSymlink},
	{name: "final symlink to a dir outside", kind: CardOpenExplorer, path: "link", setup: cardLink("AWAY", "link"), want: errCardPathSymlink},
	{name: "final symlink inside", kind: CardOpenPreview, path: "link", setup: cardLink("notes.md", "link"), want: errCardPathSymlink},
	{name: "middle symlink to a file outside", kind: CardOpenPreview, path: "link/secret.txt", setup: cardLink("AWAY", "link"), want: errCardPathOutside},
	{name: "middle symlink to a dir outside", kind: CardOpenExplorer, path: "link/dir", setup: cardLink("AWAY", "link"), want: errCardPathOutside},
	{name: "middle symlink to a missing file outside", kind: CardOpenPreview, path: "link/none.txt", setup: cardLink("AWAY", "link"), want: errCardPathOutside},
	{name: "credential file", kind: CardOpenPreview, path: ".codex/auth.json", want: errCardPathDenied},
	{name: "missing credential file", kind: CardOpenPreview, path: ".ssh/none", want: errCardPathDenied},
	{name: "credential dir", kind: CardOpenExplorer, path: ".ssh", want: errCardPathDenied},
	{name: "credential file through a dir symlink", kind: CardOpenPreview, path: "link/auth.json", setup: cardLink(".codex", "link"), want: errCardPathDenied},
	{name: "credential file through a file symlink", kind: CardOpenPreview, path: "link", setup: cardLink(".codex/auth.json", "link"), want: errCardPathDenied},
	{name: "credential dir through a symlink", kind: CardOpenExplorer, path: "link", setup: cardLink(".ssh", "link"), want: errCardPathDenied},
	{name: "credential dir under a dir symlink", kind: CardOpenExplorer, path: "link/.ssh", setup: cardLink(".", "link"), want: errCardPathDenied},
	{name: "missing file", kind: CardOpenPreview, path: "none.md", want: errCardPathMissing},
	{name: "missing dir", kind: CardOpenExplorer, path: "none", want: errCardPathMissing},
	{name: "directory for preview", kind: CardOpenPreview, path: "sub", want: errCardPathNotFile},
	{name: "root for preview", kind: CardOpenPreview, path: ".", want: errCardPathNotFile},
	{name: "file for explorer", kind: CardOpenExplorer, path: "notes.md", want: errCardPathNotDir},
	{name: "home-like file", kind: CardOpenPreview, path: "~/a.txt", want: errCardPathHome,
		setup: func(t *testing.T, f *cardOpenFixture) { writeFile(t, filepath.Join(f.root, "~", "a.txt"), "a") }},
	{name: "home-like dir", kind: CardOpenExplorer, path: "./~", want: errCardPathHome,
		setup: func(t *testing.T, f *cardOpenFixture) { writeFile(t, filepath.Join(f.root, "~", "a.txt"), "a") }},
	{name: "symlink to a home-like dir", kind: CardOpenPreview, path: "link/a.txt", want: errCardPathHome,
		setup: func(t *testing.T, f *cardOpenFixture) {
			writeFile(t, filepath.Join(f.root, "~", "a.txt"), "a")
			cardLink("~", "link")(t, f)
		}},
	{name: "NUL", kind: CardOpenPreview, path: "notes.md\x00", want: errCardPathDenied},
	{name: "invalid UTF-8", kind: CardOpenPreview, path: "notes\xff.md", want: errCardPathDenied},
}

func TestCardOpenTargetRefusals(t *testing.T) {
	for _, tc := range cardPathRefusals {
		t.Run(tc.name, func(t *testing.T) {
			f := cardFiles(t, wstestutil.CanonicalTempDir(t))
			if tc.setup != nil {
				tc.setup(t, f)
			}
			if got, err := cardOpenTarget(f.project, tc.kind, strings.ReplaceAll(tc.path, "AWAY", f.away)); !errors.Is(err, tc.want) {
				t.Fatalf("target = %q, %v, want %v", got, err, tc.want)
			}
		})
	}
}

// Only the resolved path decides whether ".." leaves the root. On Windows either
// separator traverses, and a device name is refused only inside the root.
func TestCardOpenTargetTraversal(t *testing.T) {
	f := cardFiles(t, wstestutil.CanonicalTempDir(t))
	if got, err := cardOpenTarget(f.project, CardOpenPreview, "../"+filepath.Base(f.project)+"/sub/a.txt"); err != nil || got != "sub/a.txt" {
		t.Errorf("out and back = %q, %v, want sub/a.txt", got, err)
	}
	if runtime.GOOS != "windows" {
		return
	}
	for path, want := range map[string]error{
		`..\secret.txt`:        errCardPathOutside,
		`sub\..\..\secret.txt`: errCardPathOutside,
		`sub/..\../secret.txt`: errCardPathOutside,
		`..\CON`:               errCardPathOutside,
		`C:\Windows\win.ini`:   errCardPathOutside,
		`\Windows\win.ini`:     errCardPathOutside,
		`CON`:                  errCardPathDenied,
		`con.txt`:              errCardPathDenied,
		`sub\NUL`:              errCardPathDenied,
		`..\` + filepath.Base(f.project) + `\CON`: errCardPathDenied,
		`\\server\share\a.txt`:                    errCardPathDenied,
	} {
		if got, err := cardOpenTarget(f.project, CardOpenPreview, path); !errors.Is(err, want) {
			t.Errorf("target %q = %q, %v, want %v", path, got, err, want)
		}
	}
}

// A project registered through a symlink takes paths under either spelling of
// its root and keeps the credential denial.
func TestCardOpenTargetSymlinkedRoot(t *testing.T) {
	link := filepath.Join(wstestutil.CanonicalTempDir(t), "project")
	curlSymlink(t, wstestutil.CanonicalTempDir(t), link)
	f := cardFiles(t, link)
	for _, root := range []string{link, f.root} {
		if got, err := cardOpenTarget(link, CardOpenPreview, filepath.Join(root, "sub", "a.txt")); err != nil || got != "sub/a.txt" {
			t.Errorf("target under %s = %q, %v, want sub/a.txt", root, got, err)
		}
		if got, err := cardOpenTarget(link, CardOpenPreview, filepath.Join(root, ".codex", "auth.json")); !errors.Is(err, errCardPathDenied) {
			t.Errorf("credential under %s = %q, %v, want %v", root, got, err, errCardPathDenied)
		}
	}
}

func TestCardOpenPathRefusedAtPublish(t *testing.T) {
	for _, tc := range cardPathRefusals {
		t.Run(tc.name, func(t *testing.T) {
			f := startCardOpenFixture(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			res, err := f.open(tc.kind, strings.ReplaceAll(tc.path, "AWAY", f.away))
			switch tc.name {
			case "dotdot dir", "absolute file outside", "absolute dir outside",
				"middle symlink to a file outside", "middle symlink to a dir outside":
				if err != nil || res.Status != CardOpenPendingConfirmation || res.Path != "" || res.Kind != tc.kind || res.RequestID == "" {
					t.Fatalf("outside open = %+v, %v, want path-free pending confirmation", res, err)
				}
				item, _ := f.d.cardOpens.confirmation(res.RequestID, false)
				if item == nil || item.outside == nil || item.outside.replyID != "livesession" {
					t.Fatal("accepted outside request has no retained pending decision")
				}
				if n := f.queued("livesession"); n != 0 {
					t.Errorf("confirmation entered the ordinary delivery queue: %d", n)
				}
				return
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("open = %+v, %v, want %v", res, err, tc.want)
			}
			if strings.Contains(err.Error(), f.away) || strings.Contains(err.Error(), f.root) {
				t.Errorf("refusal names an absolute path: %v", err)
			}
			if n := f.queued("livesession"); n != 0 {
				t.Errorf("a refused request left %d queued", n)
			}
		})
	}
}

// Every refusal holds again right before the write, whatever let the path in.
func TestCardOpenPathRefusedAtDrain(t *testing.T) {
	for _, tc := range cardPathRefusals {
		t.Run(tc.name, func(t *testing.T) {
			f := startCardOpenFixture(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			f.inject(t, tc.kind, strings.ReplaceAll(tc.path, "AWAY", f.away))
			f.mustOpen(t, CardOpenPreview, "sub/a.txt")
			sink := &cardSink{}
			if _, ok := f.page(t, sink); !ok {
				t.Fatal("stream ended")
			}
			assertCardPaths(t, sink, "sub/a.txt")
			if !strings.Contains(f.log.String(), "card open injected-1 discarded: failed recheck: "+tc.want.Error()) {
				t.Errorf("log lacks the refusal: %s", f.log.String())
			}
		})
	}
}

// A path that was fine when queued is refused once it is swapped.
func TestCardOpenPathSwappedBeforeDrain(t *testing.T) {
	remove := func(name string) func(*testing.T, *cardOpenFixture) {
		return func(t *testing.T, f *cardOpenFixture) {
			t.Helper()
			if err := os.RemoveAll(filepath.Join(f.root, filepath.FromSlash(name))); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name string
		kind CardOpenKind
		path string
		swap []func(*testing.T, *cardOpenFixture)
		want error
	}{
		{"file for a symlink outside", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub/a.txt"), cardLink("AWAY/secret.txt", "sub/a.txt")}, errCardPathSymlink},
		{"file for a symlink inside", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub/a.txt"), cardLink("notes.md", "sub/a.txt")}, errCardPathSymlink},
		{"file for a credential", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub/a.txt"), cardLink(".codex/auth.json", "sub/a.txt")}, errCardPathDenied},
		{"file for a credential hard link", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub/a.txt"), func(t *testing.T, f *cardOpenFixture) {
			t.Helper()
			if err := os.Link(filepath.Join(f.root, ".codex", "auth.json"), filepath.Join(f.root, "sub", "a.txt")); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
		}}, errCardPathDenied},
		{"parent for a dir outside", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub"), func(t *testing.T, f *cardOpenFixture) { writeFile(t, filepath.Join(f.away, "a.txt"), "a") }, cardLink("AWAY", "sub")}, errCardPathOutside},
		{"parent for another dir inside", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub"), cardLink("other", "sub")}, errCardOpenMoved},
		{"file for a directory", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub/a.txt"), func(t *testing.T, f *cardOpenFixture) { writeFile(t, filepath.Join(f.root, "sub", "a.txt", "x"), "x") }}, errCardPathNotFile},
		{"file removed", CardOpenPreview, "sub/a.txt", []func(*testing.T, *cardOpenFixture){remove("sub/a.txt")}, errCardPathMissing},
		{"dir for a symlink outside", CardOpenExplorer, "sub/deep", []func(*testing.T, *cardOpenFixture){remove("sub/deep"), cardLink("AWAY", "sub/deep")}, errCardPathSymlink},
		{"dir for a credential dir", CardOpenExplorer, "sub/deep", []func(*testing.T, *cardOpenFixture){remove("sub/deep"), cardLink(".ssh", "sub/deep")}, errCardPathDenied},
		{"dir for a file", CardOpenExplorer, "sub/deep", []func(*testing.T, *cardOpenFixture){remove("sub/deep"), func(t *testing.T, f *cardOpenFixture) { writeFile(t, filepath.Join(f.root, "sub", "deep"), "x") }}, errCardPathNotDir},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startCardOpenFixture(t)
			if res := f.mustOpen(t, tc.kind, tc.path); res.Status != CardOpenQueued || res.Path != tc.path {
				t.Fatalf("open = %+v, want %s queued", res, tc.path)
			}
			for _, step := range tc.swap {
				step(t, f)
			}
			sink := &cardSink{}
			if _, ok := f.page(t, sink); !ok {
				t.Fatal("stream ended")
			}
			assertCardPaths(t, sink)
			if !strings.Contains(f.log.String(), "discarded: failed recheck: "+tc.want.Error()) {
				t.Errorf("log lacks %q: %s", tc.want, f.log.String())
			}
			if n := f.queued("livesession"); n != 0 {
				t.Errorf("%d requests still queued", n)
			}
		})
	}
}

// The path checks read the disk per item, so a swap between two writes of one
// drain is caught too.
func TestCardOpenPathCheckedPerWrite(t *testing.T) {
	f := startCardOpenFixture(t)
	f.mustOpen(t, CardOpenPreview, "notes.md")
	f.mustOpen(t, CardOpenPreview, "sub/a.txt")
	sink := &cardSink{onEvent: func(sseEvent) error {
		return os.Remove(filepath.Join(f.root, "sub", "a.txt"))
	}}
	if _, ok := f.page(t, sink); !ok {
		t.Fatal("stream ended")
	}
	assertCardPaths(t, sink, "notes.md")
}

func TestCardOpenCanonicalPath(t *testing.T) {
	f := startCardOpenFixture(t)
	cardLink("sub", "alias")(t, f)
	for _, tc := range []struct {
		kind       CardOpenKind
		path, want string
	}{
		{CardOpenPreview, "sub/a.txt", "sub/a.txt"},
		{CardOpenPreview, "./sub/deep/../a.txt", "sub/a.txt"},
		{CardOpenPreview, filepath.Join(f.root, "sub", "a.txt"), "sub/a.txt"},
		{CardOpenPreview, filepath.Join(f.project, "sub", "a.txt"), "sub/a.txt"},
		{CardOpenPreview, "alias/deep/b.txt", "sub/deep/b.txt"},
		{CardOpenExplorer, "alias/deep", "sub/deep"},
		{CardOpenExplorer, "sub/", "sub"},
		{CardOpenExplorer, "", ""},
		{CardOpenExplorer, ".", ""},
		{CardOpenExplorer, f.project, ""},
		{CardOpenExplorer, f.root, ""},
	} {
		res, err := f.open(tc.kind, tc.path)
		if err != nil || res.Path != tc.want || res.Kind != tc.kind {
			t.Errorf("open %s %q = %+v, %v, want path %q", tc.kind, tc.path, res, err, tc.want)
		}
	}
}
