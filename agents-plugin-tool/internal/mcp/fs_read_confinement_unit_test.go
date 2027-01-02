package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func fsReadUnitProtection(mode, root, requested, raw string, roots ...string) (*fsProtection, *fsReadDiagnostics) {
	d := &fsReadDiagnostics{}
	r := &fsReadReach{root: root, roots: append([]string{root}, roots...), mode: mode,
		requested: requested, requestedRaw: raw, diagnostics: d}
	g := &fsCacheGuard{reach: r}
	r.guard = g
	return newFSProtection(g), d
}

func fsReadUnitWrite(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

type fsReadUnitRecordReader struct{ record wsagent.Record }

func (r fsReadUnitRecordReader) RecordByReplyID(string) (wsagent.Record, bool) {
	return r.record, true
}

func TestFSReadConfinementUnitPaths(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	root, external := filepath.Join(base, "work"), filepath.Join(base, "external")
	for _, dir := range []string{root, external, filepath.Join(external, "child")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(external, "child"), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, mode := range []string{"enforce", "warn"} {
		for _, raw := range []string{"link", "link/missing", "link/../missing", "../external/missing"} {
			t.Run(mode+"/"+raw, func(t *testing.T) {
				path := root + string(filepath.Separator) + filepath.FromSlash(raw)
				p, d := fsReadUnitProtection(mode, root, path, raw)
				err := p.CheckPath(path)
				if (err != nil) != (mode == "enforce") {
					t.Fatalf("CheckPath = %v", err)
				}
				issues, _, _, _ := decodeFSReadDiagnostic(t, d.text(fsResultBudget))
				if len(issues) != 1 || issues[0].Path != raw || issues[0].Reason != "outside_reach" {
					t.Fatalf("requested diagnostic = %+v", issues)
				}
				if strings.Contains(d.text(fsResultBudget), external) {
					t.Fatal("diagnostic disclosed resolved link target")
				}
			})
		}
	}
	inside := filepath.Join(root, "missing")
	p, d := fsReadUnitProtection("enforce", root, inside, "missing")
	if err := p.CheckPath(inside); err != nil || d.active {
		t.Fatalf("admitted missing target: %v, diagnostic=%v", err, d.active)
	}
}

func TestFSReadConfinementUnitCanonicalGrant(t *testing.T) {
	base := wstestutil.CanonicalTempDir(t)
	root, grant, outside := filepath.Join(base, "work"), filepath.Join(base, "grant"), filepath.Join(base, "outside")
	for _, path := range []string{root, grant, outside} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(grant, "file")
	p, d := fsReadUnitProtection("enforce", root, path, path, grant)
	if err := p.CheckPath(path); err != nil || d.active {
		t.Fatalf("canonical grant refused: %v", err)
	}
	if err := os.Remove(grant); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, grant); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := p.CheckPath(path); !errors.Is(err, errFSReadConfinement) {
		t.Fatalf("retargeted grant widened reach: %v", err)
	}
	if p.guard.reach.contains(filepath.Join(outside, "file")) {
		t.Fatal("grant was re-resolved")
	}
}

func TestFSReadConfinementUnitHandles(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	path := filepath.Join(root, "file")
	fsReadUnitWrite(t, path)
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"enforce", "warn"} {
		for _, unavailable := range []bool{false, true} {
			t.Run(mode+"/unavailable="+map[bool]string{false: "false", true: "true"}[unavailable], func(t *testing.T) {
				p, d := fsReadUnitProtection(mode, root, path, "file")
				p.guard.reach.handlePath = func(*os.File) (string, bool) {
					return filepath.Join(outside, "private-resolved-target"), !unavailable
				}
				if err := p.CheckPath(path); err != nil {
					t.Fatal(err)
				}
				err := p.CheckOpened(f, info)
				if (err != nil) != (mode == "enforce") {
					t.Fatalf("CheckOpened = %v", err)
				}
				issues, _, _, _ := decodeFSReadDiagnostic(t, d.text(fsResultBudget))
				reason := "outside_reach"
				if unavailable {
					reason = "unverified_handle"
				}
				if len(issues) != 1 || issues[0].Path != "file" || issues[0].Reason != reason || len(d.walked.entries) != 0 {
					t.Fatalf("handle diagnostic = %+v; walked=%d", issues, len(d.walked.entries))
				}
				if strings.Contains(d.text(fsResultBudget), "private-resolved-target") {
					t.Fatal("diagnostic disclosed handle path")
				}
			})
		}
	}
	// Without a seam, an ordinary opened file must be admitted by its real path.
	p, _ := fsReadUnitProtection("enforce", root, path, "file")
	if _, available := fsHandlePath(f); available {
		if err := p.CheckOpened(f, info); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFSReadConfinementUnitEntries(t *testing.T) {
	root := wstestutil.CanonicalTempDir(t)
	outside := wstestutil.CanonicalTempDir(t)
	link := filepath.Join(root, "link")
	fsReadUnitWrite(t, filepath.Join(outside, "file"))
	if err := os.Symlink(filepath.Join(outside, "file"), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"enforce", "warn"} {
		t.Run(mode, func(t *testing.T) {
			p, d := fsReadUnitProtection(mode, root, root, ".")
			if denied := p.DeniesLink(link); denied != (mode == "enforce") {
				t.Fatalf("DeniesLink = %v", denied)
			}
			if err := p.CheckEntry(link, entries[0]); (err != nil) != (mode == "enforce") {
				t.Fatalf("CheckEntry = %v", err)
			}
			if len(d.requested.entries) != 0 || len(d.walked.entries) != 1 {
				t.Fatalf("entry diagnostics: requested=%d walked=%d", len(d.requested.entries), len(d.walked.entries))
			}
			if denied := p.DeniesEntry(root, outside, "file"); denied != (mode == "enforce") {
				t.Fatalf("opened parent escape = %v", denied)
			}
		})
	}
}

func TestFSReadConfinementUnitAuthorityAndConfig(t *testing.T) {
	s, key := doTestServer(t)
	s.conversation = wsmailbox.ReplyID(key)
	rec := wsagent.Record{ReplyID: s.conversation, WSKey: key, Root: s.root,
		Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: "parent"}}
	reader := newTestRecordReader(rec)
	s.recordReader = reader
	level := wsfs.AuthorityReadOnly
	grants := []string{wstestutil.CanonicalTempDir(t)}
	s.fileWrites = &FileWriteSession{Root: s.root, CurrentAuthority: func() wsfs.Authority { return level }, LiveAuthority: true,
		Grants: func() wsfs.CapabilityGrants { return wsfs.CapabilityGrants{ReadRoots: grants} }}
	set := func(mode string) {
		t.Helper()
		if err := s.sessions.setOverride(key, wsconfig.ItemFSReadConfinement, mode); err != nil {
			t.Fatal(err)
		}
	}
	admit := func() (*fsReadReach, error, *fsReadDiagnostics) {
		d := &fsReadDiagnostics{}
		r, err := s.admitFSRead("requested", d)
		return r, err, d
	}
	set("enforce")
	r, err, _ := admit()
	if err != nil || r == nil || r.key != key || r.root != s.fileWrites.Root || r.mode != "enforce" {
		t.Fatalf("bound child admission: %+v, %v", r, err)
	}
	grant := grants[0]
	grants[0] = wstestutil.CanonicalTempDir(t)
	if !r.contains(filepath.Join(grant, "file")) || r.contains(filepath.Join(grants[0], "file")) {
		t.Fatal("per-call grant snapshot aliases live grant storage")
	}
	for _, invalid := range []wsfs.Authority{"", "unexpected"} {
		level = invalid
		_, err, d := admit()
		if !errors.Is(err, errFSReadConfinement) || !strings.Contains(d.text(fsResultBudget), "invalid_authority") {
			t.Fatalf("authority %q: %v %s", level, err, d.text(fsResultBudget))
		}
	}
	level = wsfs.AuthorityWorkdirWrite
	set("warn")
	if r, err, _ := admit(); err != nil || r == nil || r.mode != "warn" {
		t.Fatalf("mode did not refresh: %+v %v", r, err)
	}
	set("invalid-private-mode")
	if _, err, d := admit(); !errors.Is(err, errFSReadConfinement) || !strings.Contains(d.text(fsResultBudget), "config_error") || strings.Contains(d.text(fsResultBudget), "invalid-private-mode") {
		t.Fatalf("invalid config: %v %s", err, d.text(fsResultBudget))
	}
	set("off")
	level = ""
	if r, err, d := admit(); err != nil || r != nil || d.active {
		t.Fatalf("off did not preserve legacy: %+v %v", r, err)
	}
	set("enforce")
	level = wsfs.AuthorityFull
	if r, err, d := admit(); err != nil || r != nil || d.active {
		t.Fatalf("full exemption: %+v %v", r, err)
	}
	level = wsfs.AuthorityReadOnly
	rec.Lead, rec.Parent = true, nil
	reader.Set(rec)
	if r, err, d := admit(); err != nil || r != nil || d.active {
		t.Fatalf("top-level lead exemption: %+v %v", r, err)
	}
	rec.Lead, rec.Parent = false, &wsagent.ParentRef{ReplyID: "parent"}
	rec.ReplyID = "another-conversation"
	s.recordReader = fsReadUnitRecordReader{record: rec}
	s.env = newProcEnv(append(s.environ(), wsagent.EnvAgentSessionKey+"="+key))
	if _, err, d := admit(); !errors.Is(err, errFSReadConfinement) || !strings.Contains(d.text(fsResultBudget), "identity_error") {
		t.Fatalf("mismatched record: %v %s", err, d.text(fsResultBudget))
	}
	rec.ReplyID, rec.WSKey, rec.Lead, rec.Parent = s.conversation, "invalid-private-key", true, nil
	s.recordReader = fsReadUnitRecordReader{record: rec}
	if _, err, d := admit(); !errors.Is(err, errFSReadConfinement) || !strings.Contains(d.text(fsResultBudget), "identity_error") || strings.Contains(d.text(fsResultBudget), "invalid-private-key") {
		t.Fatalf("invalid lead key bypassed bound session setting: %v %s", err, d.text(fsResultBudget))
	}
}

func TestFSReadConfinementUnitSilentExplore(t *testing.T) {
	f := newRouterAttachmentFixture(t)
	// The production runner returns a canonical root through its live binding.
	f.b.root = fsGuardResolve(f.root)
	if f.s.fileWrites != nil {
		t.Fatal("silent profile unexpectedly has a write binding")
	}
	setMode := func(mode string) {
		t.Helper()
		if err := f.s.sessions.setOverride(f.hosted, wsconfig.ItemFSReadConfinement, mode); err != nil {
			t.Fatal(err)
		}
	}
	setMode("enforce")
	var d fsReadDiagnostics
	r, err := f.s.admitFSRead("local", &d)
	if err != nil || r == nil || r.root != f.b.root || r.key != routerAttachmentKey || len(r.roots) != 1 {
		t.Fatalf("live silent admission: %+v %v %s", r, err, d.text(fsResultBudget))
	}
	// Config identity must not consume or depend on the attachment-only owner
	// lookup; refusing that exception still allows ordinary confined reads.
	if f.b.lookups != 0 {
		t.Fatal("config lookup consumed attachment ownership")
	}
	f.b.owner = ""
	if _, err := f.s.admitFSRead("local", &d); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.b.root, "local")
	fsReadUnitWrite(t, path)
	resp := f.call("fs.read", map[string]any{"path": path})
	if responseIsError(resp) || !strings.Contains(doResponseText(resp), "fixture") {
		t.Fatal(doResponseText(resp))
	}
	outside := filepath.Join(wstestutil.CanonicalTempDir(t), "missing")
	resp = f.call("fs.read", map[string]any{"path": outside})
	if !responseIsError(resp) || !strings.Contains(doResponseText(resp), "fs_read_confinement") {
		t.Fatal("silent child was not confined: " + doResponseText(resp))
	}
	setMode("warn")
	if r, err := f.s.admitFSRead("local", &d); err != nil || r == nil || r.mode != "warn" {
		t.Fatalf("silent live config update: %+v %v", r, err)
	}
	// An existing, invalid write binding cannot borrow the silent fallback.
	f.s.fileWrites = &FileWriteSession{Root: f.b.root}
	if _, err := f.s.admitFSRead("local", &d); !errors.Is(err, errFSReadConfinement) {
		t.Fatalf("silent fallback bypassed invalid file authority: %v", err)
	}
}

func TestFSReadConfinementUnitConfigErrors(t *testing.T) {
	s, key := doTestServer(t)
	if mode, err := s.resolveFSReadConfinement(key, s.root); err != nil || mode != "off" {
		t.Fatalf("absent setting: %q %v", mode, err)
	}
	path := filepath.Join(s.root, ".ws-workflow", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("malformed-private-input"), 0600); err != nil {
		t.Fatal(err)
	}
	wsconfig.InvalidatePath(path)
	if _, err := s.resolveFSReadConfinement(key, s.root); !errors.Is(err, errFSReadConfinement) {
		t.Fatalf("malformed selected config silently became off: %v", err)
	}
	if err := s.sessions.setOverride(key, wsconfig.ItemFSReadConfinement, "off"); err != nil {
		t.Fatal(err)
	}
	if mode, err := s.resolveFSReadConfinement(key, s.root); err != nil || mode != "off" {
		t.Fatalf("shadowed malformed config defeated resolved off: %q %v", mode, err)
	}
	if _, err := s.resolveFSReadConfinement("missing-session", s.root); !errors.Is(err, errFSReadConfinement) {
		t.Fatalf("unreadable session config silently fell through: %v", err)
	}
}

func TestFSReadConfinementUnitMandatoryDenials(t *testing.T) {
	root, cache, home := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	credential := filepath.Join(home, ".ssh", "secret")
	if err := os.MkdirAll(filepath.Dir(credential), 0700); err != nil {
		t.Fatal(err)
	}
	fsReadUnitWrite(t, credential)
	for _, mode := range []string{"warn", "enforce"} {
		t.Run(mode, func(t *testing.T) {
			for _, path := range []string{credential, filepath.Join(cache, "private", "missing")} {
				p, d := fsReadUnitProtection(mode, root, path, "requested")
				p.guard.roots = []fsGuardRoot{{segments: fsGuardSegments(cache)}}
				if err := p.CheckPath(path); err == nil || errors.Is(err, errFSReadConfinement) || d.active {
					t.Fatalf("mandatory protection must precede reach: %v, diagnostic=%v", err, d.active)
				}
			}
			artifact := filepath.Join(cache, "proj", "project", "review-paths", "missing")
			p, d := fsReadUnitProtection(mode, root, artifact, "requested")
			p.guard.roots = []fsGuardRoot{{segments: fsGuardSegments(cache)}}
			if err := p.CheckPath(artifact); err != nil || d.active {
				t.Fatalf("sanctioned artifact refused: %v", err)
			}
		})
	}
}

func TestFSReadConfinementUnitExactFileHandle(t *testing.T) {
	root, state := wstestutil.CanonicalTempDir(t), wstestutil.CanonicalTempDir(t)
	path := filepath.Join(state, "screenshots", "shot-1-0123456789abcdef.png")
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"warn", "enforce"} {
		p, d := fsReadUnitProtection(mode, root, path, "requested")
		p.guard.roots = []fsGuardRoot{{segments: fsGuardSegments(state), state: true}}
		p.guard.reach.handlePath = func(*os.File) (string, bool) { return "", false }
		if err := p.CheckPath(path); err != nil {
			t.Fatal(err)
		}
		if err := p.CheckOpened(f, info); !errors.Is(err, errFSCacheProtected) || d.active {
			t.Fatalf("%s exact-file directory handle: %v diagnostic=%v", mode, err, d.active)
		}
	}
	volumeRoot := filepath.VolumeName(root) + string(filepath.Separator)
	if !fsReadWithin(volumeRoot, root) || fsReadWithin(root, volumeRoot) {
		t.Fatal("volume-root containment is incorrect")
	}
}
