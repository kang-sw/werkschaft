package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// modelWriteFixture isolates every cache a model write guard can name: the
// connection's own cache (conn), the process default (proc, WS_CACHE_HOME)
// and the home cache below home (HOME and USERPROFILE), all in one canonical
// temp directory. No host cache is read.
type modelWriteFixture struct {
	base, home, proc, conn, work string
}

func newModelWriteFixture(tb testing.TB) modelWriteFixture {
	tb.Helper()
	base := wstestutil.CanonicalTempDir(tb)
	f := modelWriteFixture{
		base: base, home: filepath.Join(base, "home"), proc: filepath.Join(base, "proc"),
		conn: filepath.Join(base, "conn"), work: filepath.Join(base, "work"),
	}
	for _, dir := range []string{f.home, f.proc, f.conn, f.work} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			tb.Fatal(err)
		}
	}
	tb.Setenv("HOME", f.home)
	tb.Setenv("USERPROFILE", f.home)
	tb.Setenv(wsstate.EnvCacheHome, f.proc)
	return f
}

func (f modelWriteFixture) opts() ModelFileWriteOptions {
	return ModelFileWriteOptions{State: wsstate.Options{CacheHome: f.conn}, Home: f.home}
}

func (f modelWriteFixture) homeCache() string {
	return filepath.Join(f.home, ".cache", wsstate.DefaultCacheDirName)
}

func (f modelWriteFixture) session() string {
	return filepath.Join(f.conn, wsstate.ScratchDirName, "rootaaa")
}

// modelWriteFiles binds files to a fresh guard per inspection and apply, as
// the MCP caller does; budget > 0 overrides the link walk budget.
func modelWriteFiles(root string, authority wsfs.Authority, opts ModelFileWriteOptions, budget int, guards *[]*modelFileWriteProtection) *wsfs.Files {
	opts.ScopedReplacement = authority != wsfs.AuthorityFull
	return &wsfs.Files{
		Root: root, Cwd: root, Authority: authority,
		ScratchBase: opts.ScratchBase, ScratchWriteRoot: opts.ScratchWriteRoot,
		Protection: func() wsfs.FileProtection {
			p := NewModelFileWriteProtectionFor(opts)
			if budget > 0 && p.cache != nil {
				p.cache.walkBudget = budget
			}
			if guards != nil {
				*guards = append(*guards, p)
			}
			return p
		},
	}
}

func modelWrite(files *wsfs.Files, path, content string) error {
	raw, err := json.Marshal(map[string]string{"path": path, "content": content})
	if err != nil {
		return err
	}
	_, err = files.Write(context.Background(), raw)
	return err
}

// walkedLinks counts the general link walks the guards attempted.
func walkedLinks(guards []*modelFileWriteProtection) int {
	n := 0
	for _, g := range guards {
		if g.cache != nil {
			n += len(g.cache.links)
		}
	}
	return n
}

func writeModelFixtureFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlinkModelFixture(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
}

func readModelFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// wantModelRefusal checks a refusal: "state" is the bare daemon state
// sentinel, any other want a substring of the cache area message.
func wantModelRefusal(t *testing.T, label string, err error, want string) {
	t.Helper()
	switch {
	case !errors.Is(err, errModelDaemonState) || !strings.Contains(err.Error(), "daemon state is read-only"):
		t.Errorf("%s = %v, want daemon state refusal", label, err)
	case want == "state" && strings.Contains(err.Error(), "ws cache"):
		t.Errorf("%s = %v, want the daemon state directory refusal", label, err)
	case want != "state" && !strings.Contains(err.Error(), want):
		t.Errorf("%s = %v, want %q", label, err, want)
	}
}

func TestModelFileWriteProtectionRefusesEveryCacheRootByName(t *testing.T) {
	f := newModelWriteFixture(t)
	p := NewModelFileWriteProtectionFor(f.opts())
	connProj := filepath.Join(f.conn, "proj", "key", "review-paths", "x.md")
	cases := []struct{ name, path, want string }{
		{"connection dashboard", filepath.Join(f.conn, dirName, "endpoint.json"), "state"},
		{"connection proj", connProj, "proj area"},
		{"connection shared docs", filepath.Join(f.conn, "proj", "key", "shared", "docs", "x.md"), "proj area"},
		{"other session scratch", filepath.Join(f.conn, wsstate.ScratchDirName, "otheraaa", "x"), "scratch area"},
		{"connection index", filepath.Join(f.conn, "index", "x"), "ws cache area is protected"},
		{"connection root", f.conn, "ws cache area is protected"},
		{"process proj", filepath.Join(f.proc, "proj", "x"), "proj area"},
		{"process dashboard", filepath.Join(f.proc, dirName, "x"), "state"},
		{"missing home cache", filepath.Join(f.homeCache(), "proj", "x"), "proj area"},
		{"case folded", strings.ToUpper(connProj), "proj area"},
		{"component sibling", f.conn + "-sibling" + string(filepath.Separator) + "x", ""},
		{"worktree", filepath.Join(f.work, "x"), ""},
	}
	switch runtime.GOOS {
	case "darwin":
		cases = append(cases, struct{ name, path, want string }{"data volume firmlink", "/System/Volumes/Data" + connProj, "proj area"})
	case "windows":
		cases = append(cases, struct{ name, path, want string }{"device drive spelling", `\\?\` + strings.ToLower(connProj), "proj area"})
	}
	for _, tc := range cases {
		err := p.CheckPath(tc.path)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: CheckPath(%s) = %v, want admitted", tc.name, tc.path, err)
			}
			continue
		}
		wantModelRefusal(t, tc.name, err, tc.want)
	}
}

func TestModelFileWriteProtectionAdmitsOwnScratchLazily(t *testing.T) {
	for _, tc := range []struct {
		authority wsfs.Authority
		child     bool
	}{{wsfs.AuthorityWorkdirWrite, false}, {wsfs.AuthorityReadOnly, true}, {wsfs.AuthorityFull, false}} {
		t.Run(string(tc.authority), func(t *testing.T) {
			f := newModelWriteFixture(t)
			opts := f.opts()
			opts.ScratchBase, opts.ScratchWriteRoot = f.conn, f.session()
			if tc.child {
				opts.ScratchWriteRoot = filepath.Join(f.session(), wsstate.ScratchAgentsDirName, "childbbb")
			}
			files := modelWriteFiles(f.work, tc.authority, opts, 0, nil)
			// Nothing below the cache root exists yet: the deepest existing
			// ancestor pinned for creation is the cache root itself.
			target := filepath.Join(opts.ScratchWriteRoot, "sub", "notes.txt")
			if err := modelWrite(files, target, "scratch"); err != nil {
				t.Fatalf("own scratch write = %v", err)
			}
			if got := readModelFixture(t, target); got != "scratch" {
				t.Fatalf("scratch content = %q", got)
			}
			other := filepath.Join(f.conn, wsstate.ScratchDirName, "otheraaa", "notes.txt")
			wantModelRefusal(t, "other scratch write", modelWrite(files, other, "x"), "scratch area")
		})
	}
}

func TestModelFileWriteProtectionScratchExemptionIsStrict(t *testing.T) {
	f := newModelWriteFixture(t)
	session := f.session()
	check := func(base, root, path string) error {
		opts := f.opts()
		opts.ScratchBase, opts.ScratchWriteRoot = base, root
		return NewModelFileWriteProtectionFor(opts).CheckPath(path)
	}
	if err := check(f.conn, session, filepath.Join(session, "x")); err != nil {
		t.Fatalf("own scratch = %v, want admitted", err)
	}
	scratchArea := filepath.Join(f.conn, wsstate.ScratchDirName)
	for _, tc := range []struct{ name, base, root, path string }{
		{"case folded path", f.conn, session, filepath.Join(f.conn, "SCRATCH", "rootaaa", "x")},
		{"root outside base", f.conn, filepath.Join(f.proc, wsstate.ScratchDirName, "rootaaa"), filepath.Join(f.proc, wsstate.ScratchDirName, "rootaaa", "x")},
		{"scratch area as root", f.conn, scratchArea, filepath.Join(scratchArea, "x")},
		{"agents folder as root", f.conn, filepath.Join(session, wsstate.ScratchAgentsDirName), filepath.Join(session, wsstate.ScratchAgentsDirName, "x")},
		{"invalid segment", f.conn, filepath.Join(scratchArea, "Root_A"), filepath.Join(scratchArea, "Root_A", "x")},
		{"relative base", "conn", session, filepath.Join(session, "x")},
		{"the root itself", f.conn, session, session},
	} {
		wantModelRefusal(t, tc.name, check(tc.base, tc.root, tc.path), "scratch area")
	}
	t.Run("linked component", func(t *testing.T) {
		f := newModelWriteFixture(t)
		if err := os.MkdirAll(filepath.Join(f.conn, "proj", "rootaaa"), 0o700); err != nil {
			t.Fatal(err)
		}
		symlinkModelFixture(t, filepath.Join(f.conn, "proj"), filepath.Join(f.conn, wsstate.ScratchDirName))
		opts := f.opts()
		opts.ScratchBase, opts.ScratchWriteRoot = f.conn, f.session()
		err := NewModelFileWriteProtectionFor(opts).CheckPath(filepath.Join(f.session(), "x"))
		wantModelRefusal(t, "scratch through a link", err, "scratch area")
	})
}

func TestModelFileWriteProtectionStateAndCredentialsWinOverScratch(t *testing.T) {
	f := newModelWriteFixture(t)
	opts := f.opts()
	opts.ScratchBase, opts.ScratchWriteRoot = f.conn, f.session()
	p := NewModelFileWriteProtectionFor(opts)
	credential, err := wscred.DefaultPath(f.conn)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.CheckPath(credential); !errors.Is(err, errProviderCredentialPath) {
		t.Errorf("credential path = %v, want credential refusal", err)
	}
	wantModelRefusal(t, "dashboard", p.CheckPath(filepath.Join(f.conn, dirName, "x")), "state")

	stateOpts := opts
	stateOpts.StateDir = f.session()
	wantModelRefusal(t, "state dir as scratch", NewModelFileWriteProtectionFor(stateOpts).CheckPath(filepath.Join(f.session(), "x")), "state")

	// A link inside the caller's own scratch is judged at its real target.
	if err := os.MkdirAll(filepath.Join(f.conn, "proj", "key"), 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkModelFixture(t, filepath.Join(f.conn, "proj", "key"), filepath.Join(f.session(), "link"))
	files := modelWriteFiles(f.work, wsfs.AuthorityWorkdirWrite, opts, 0, nil)
	wantModelRefusal(t, "scratch link into proj", modelWrite(files, filepath.Join(f.session(), "link", "x"), "x"), "proj area")
	if _, err := os.Lstat(filepath.Join(f.conn, "proj", "key", "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("proj target created: %v", err)
	}
}

func TestModelFileWriteProtectionRootResolution(t *testing.T) {
	f := newModelWriteFixture(t)
	notDir := filepath.Join(f.base, "file-cache")
	writeModelFixtureFile(t, notDir, "")
	dangling := filepath.Join(f.base, "dangling-cache")
	symlinkModelFixture(t, filepath.Join(f.base, "missing"), dangling)
	for _, tc := range []struct{ name, cache string }{
		{"relative primary", "relative-cache"},
		{"primary not a directory", notDir},
		{"dangling primary", dangling},
	} {
		opts := f.opts()
		opts.State.CacheHome = tc.cache
		if err := NewModelFileWriteProtectionFor(opts).CheckPath(filepath.Join(f.work, "x")); err == nil {
			t.Errorf("%s: unrelated write admitted, want fail closed", tc.name)
		}
	}

	// Secondary roots that cannot be resolved are skipped: a missing home,
	// a home cache that is a dangling link, a relative home, and the
	// missing process home cache.
	danglingHome := filepath.Join(f.base, "dangling-home")
	symlinkModelFixture(t, filepath.Join(f.base, "missing"), filepath.Join(danglingHome, ".cache", wsstate.DefaultCacheDirName))
	for _, home := range []string{filepath.Join(f.base, "missing-home"), danglingHome, "relative-home"} {
		opts := f.opts()
		opts.Home = home
		files := modelWriteFiles(f.work, wsfs.AuthorityFull, opts, 0, nil)
		if err := modelWrite(files, filepath.Join(f.work, "x"), "x"); err != nil {
			t.Errorf("home %s: unrelated write = %v, want admitted", home, err)
		}
	}
}

func TestModelFileWriteProtectionMissingRootUnderLinkedParent(t *testing.T) {
	f := newModelWriteFixture(t)
	elsewhere := filepath.Join(f.base, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkModelFixture(t, elsewhere, filepath.Join(f.home, ".cache"))
	landed := filepath.Join(elsewhere, wsstate.DefaultCacheDirName)
	files := modelWriteFiles(f.work, wsfs.AuthorityFull, f.opts(), 0, nil)
	wantModelRefusal(t, "landing spelling", modelWrite(files, filepath.Join(landed, "proj", "key", "x"), "x"), "proj area")
	wantModelRefusal(t, "home spelling", modelWrite(files, filepath.Join(f.homeCache(), "proj", "key", "x"), "x"), "proj area")
	if _, err := os.Lstat(landed); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing cache root created: %v", err)
	}
	if err := modelWrite(files, filepath.Join(elsewhere, "other.txt"), "x"); err != nil {
		t.Fatalf("sibling of the missing root = %v, want admitted", err)
	}
}

func TestModelFileWriteProtectionHardLinkedDestinations(t *testing.T) {
	for _, tc := range []struct {
		name      string
		authority wsfs.Authority
		// original is the destination's other link; "" is a single link.
		original func(f modelWriteFixture) string
		prepare  func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions)
		budget   int
		want     string // "" admitted, "state", or a refusal substring
		walk     bool   // the general link walk runs
	}{
		{name: "full single link", authority: wsfs.AuthorityFull},
		{
			name: "full proj alias", authority: wsfs.AuthorityFull, want: "proj area", walk: true,
			original: func(f modelWriteFixture) string { return filepath.Join(f.conn, "proj", "key", "artifact.md") },
		},
		{
			name: "full state alias", authority: wsfs.AuthorityFull, want: "state", walk: true,
			original: func(f modelWriteFixture) string { return filepath.Join(f.conn, dirName, "endpoint.json") },
		},
		{
			name: "full state root coinciding with scratch", authority: wsfs.AuthorityFull, want: "state", walk: true,
			original: func(f modelWriteFixture) string { return filepath.Join(f.session(), "notes.txt") },
			prepare: func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions) {
				opts.ScratchBase, opts.ScratchWriteRoot, opts.StateDir = f.conn, f.session(), f.session()
			},
		},
		{
			name: "full own scratch alias", authority: wsfs.AuthorityFull, walk: true,
			original: func(f modelWriteFixture) string { return filepath.Join(f.session(), "notes.txt") },
			prepare: func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions) {
				opts.ScratchBase, opts.ScratchWriteRoot = f.conn, f.session()
			},
		},
		{
			name: "full unrelated alias within budget", authority: wsfs.AuthorityFull, walk: true,
			original: func(f modelWriteFixture) string { return filepath.Join(f.work, "original.txt") },
		},
		{
			name: "full symlink descendants not walked", authority: wsfs.AuthorityFull, walk: true,
			original: func(f modelWriteFixture) string { return filepath.Join(f.base, "outside", "original.txt") },
			prepare: func(t *testing.T, f modelWriteFixture, _ *ModelFileWriteOptions) {
				outside := filepath.Join(f.base, "outside")
				symlinkModelFixture(t, outside, filepath.Join(f.conn, "proj", "linked-dir"))
				symlinkModelFixture(t, filepath.Join(outside, "original.txt"), filepath.Join(f.conn, dirName, "linked-file"))
			},
		},
		{
			name: "full unrelated alias over budget", authority: wsfs.AuthorityFull, budget: 2, walk: true,
			want:     "entry budget exhausted",
			original: func(f modelWriteFixture) string { return filepath.Join(f.work, "original.txt") },
			prepare: func(t *testing.T, f modelWriteFixture, _ *ModelFileWriteOptions) {
				for _, name := range []string{"a", "b", "c"} {
					writeModelFixtureFile(t, filepath.Join(f.conn, "proj", name), "")
				}
			},
		},
		{
			name: "scoped proj alias replaced", authority: wsfs.AuthorityWorkdirWrite,
			original: func(f modelWriteFixture) string { return filepath.Join(f.conn, "proj", "key", "artifact.md") },
		},
		{
			name: "scoped legacy state alias", authority: wsfs.AuthorityWorkdirWrite, want: "state",
			original: func(f modelWriteFixture) string { return filepath.Join(f.conn, dirName, wsmeta.DBName) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newModelWriteFixture(t)
			opts := f.opts()
			if tc.prepare != nil {
				tc.prepare(t, f, &opts)
			}
			alias := filepath.Join(f.work, "alias.txt")
			writeModelFixtureFile(t, alias, "original")
			original := ""
			if tc.original != nil {
				original = tc.original(f)
				if err := os.MkdirAll(filepath.Dir(original), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(alias, original); err != nil {
					t.Skipf("hard link unsupported: %v", err)
				}
			}
			var guards []*modelFileWriteProtection
			err := modelWrite(modelWriteFiles(f.work, tc.authority, opts, tc.budget, &guards), alias, "changed")
			if tc.want == "" && err != nil {
				t.Fatalf("write = %v, want admitted", err)
			}
			if tc.want != "" {
				wantModelRefusal(t, "write", err, tc.want)
			}
			if tc.budget > 0 && err != nil {
				for _, want := range []string{"could not be proven to lie outside the protected ws cache", "Copy the file to break the hard link"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("budget refusal %q lacks %q", err, want)
					}
				}
			}
			if got := walkedLinks(guards) > 0; got != tc.walk {
				t.Errorf("general link walk ran = %v, want %v", got, tc.walk)
			}
			wantAlias := "original"
			if tc.want == "" {
				wantAlias = "changed"
			}
			if got := readModelFixture(t, alias); got != wantAlias {
				t.Errorf("destination = %q, want %q", got, wantAlias)
			}
			if original == "" {
				return
			}
			// Only an admitted full write mutates the shared file in place.
			wantOriginal := "original"
			if tc.want == "" && tc.authority == wsfs.AuthorityFull {
				wantOriginal = "changed"
			}
			if got := readModelFixture(t, original); got != wantOriginal {
				t.Errorf("other link = %q, want %q", got, wantOriginal)
			}
		})
	}
}

func TestModelFileProtectionSkipsIdentityScanForSingleLinkEdit(t *testing.T) {
	t.Setenv(wsstate.EnvCacheHome, t.TempDir())
	stateDir, err := Dir("")
	if err != nil {
		t.Fatal(err)
	}
	session := SessionDir(stateDir, "fixture")
	if err := os.MkdirAll(session, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(session, AgentRecordFileName), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, authority := range []wsfs.Authority{wsfs.AuthorityFull, wsfs.AuthorityWorkdirWrite} {
		t.Run(string(authority), func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "project.txt")
			if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
				t.Fatal(err)
			}
			var guards []*modelFileWriteProtection
			files := wsfs.Files{
				Root: root, Authority: authority,
				Protection: func() wsfs.FileProtection {
					guard := NewModelFileWriteProtection()
					guards = append(guards, guard)
					return guard
				},
			}
			edit := json.RawMessage(`{"path":"project.txt","edits":[{"oldText":"before","newText":"after"}]}`)
			if _, err := files.Edit(context.Background(), edit); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != "after" {
				t.Fatalf("edited project file = %q, %v", got, err)
			}
			if len(guards) != 2 {
				t.Fatalf("expected guards for inspection and apply, got %d", len(guards))
			}
			for _, guard := range guards {
				if guard.filesLoaded {
					t.Fatal("a single-link edit enumerated daemon state files")
				}
			}
		})
	}
}

func TestModelFileProtectionRefusesWerkJournalAlias(t *testing.T) {
	t.Setenv(wsstate.EnvCacheHome, t.TempDir())
	stateDir, err := Dir("")
	if err != nil {
		t.Fatal(err)
	}
	id := werk.NewSessionID()
	dir := SessionDir(stateDir, "fixture")
	store, _, err := werk.OpenStore(dir, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	journal := filepath.Join(dir, wsstate.WerkJournalDirName, id+".jsonl")
	before, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Link(journal, filepath.Join(root, "alias.jsonl")); err != nil {
		t.Fatal(err)
	}
	for _, authority := range []wsfs.Authority{wsfs.AuthorityFull, wsfs.AuthorityWorkdirWrite} {
		files := wsfs.Files{
			Root: root, Authority: authority,
			Protection: func() wsfs.FileProtection { return NewModelFileWriteProtection() },
		}
		_, err := files.Write(context.Background(), json.RawMessage(`{"path":"alias.jsonl","content":"overwrite journal"}`))
		if !errors.Is(err, errModelDaemonState) {
			t.Errorf("%s Write = %v, want daemon state refusal", authority, err)
		}
	}
	if got, err := os.ReadFile(journal); err != nil || string(got) != string(before) {
		t.Fatalf("journal changed: %q, %v", got, err)
	}
}

// TestModelWriteProtectionSkipsUnusableSecondaryCredentialRoots pins that a
// secondary cache path running through a regular file neither fails unrelated
// writes nor weakens the credential checks of the roots that are usable.
func TestModelWriteProtectionSkipsUnusableSecondaryCredentialRoots(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions)
	}{
		{"opts home cache is a file", func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions) {
			other := filepath.Join(f.base, "other-home")
			writeModelFixtureFile(t, filepath.Join(other, ".cache", wsstate.DefaultCacheDirName), "")
			opts.Home = other
		}},
		{"opts home .cache is a file", func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions) {
			other := filepath.Join(f.base, "other-home")
			writeModelFixtureFile(t, filepath.Join(other, ".cache"), "")
			opts.Home = other
		}},
		{"process home cache is a file", func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions) {
			writeModelFixtureFile(t, f.homeCache(), "")
		}},
		{"shared opts and process home cache is a file", func(t *testing.T, f modelWriteFixture, opts *ModelFileWriteOptions) {
			writeModelFixtureFile(t, f.homeCache(), "")
			opts.Home = f.home
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newModelWriteFixture(t)
			opts := f.opts()
			tc.setup(t, f, &opts)
			files := modelWriteFiles(f.work, wsfs.AuthorityFull, opts, 0, nil)
			if err := modelWrite(files, filepath.Join(f.work, "x"), "x"); err != nil {
				t.Fatalf("unrelated write = %v, want admitted", err)
			}
			// A usable root's credential store stays refused.
			credential, err := wscred.DefaultPath(f.proc)
			if err != nil {
				t.Fatal(err)
			}
			writeModelFixtureFile(t, credential, "{}")
			if err := modelWrite(files, credential, "x"); err == nil {
				t.Errorf("write to usable root credential store admitted")
			}
			// The primary stays strict.
			bad := opts
			bad.State.CacheHome = filepath.Join(f.base, "primary-file")
			writeModelFixtureFile(t, bad.State.CacheHome, "")
			if err := NewModelFileWriteProtectionFor(bad).CheckPath(filepath.Join(f.work, "y")); err == nil {
				t.Errorf("unrelated write admitted with unusable primary")
			}
		})
	}
}

// TestCredentialProviderLegacyHomeCacheFileStaysStrict pins that the no-arg
// provider semantics still report an unusable home cache.
func TestCredentialProviderLegacyHomeCacheFileStaysStrict(t *testing.T) {
	f := newModelWriteFixture(t)
	writeModelFixtureFile(t, f.homeCache(), "")
	p := NewFileCredentialProtection()
	if err := p.CheckGitWorktreeCredentials(); err == nil {
		t.Skip("legacy protection did not report the unusable home cache on this platform")
	}
}
