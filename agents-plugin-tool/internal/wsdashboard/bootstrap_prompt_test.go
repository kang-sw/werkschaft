package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestBootstrapMarkerMatchesMCP(t *testing.T) {
	for _, rel := range []string{
		filepath.Join("..", "mcp", "bootstrap_alarm.go"),
		"bootstrap_prompt.go",
	} {
		raw, err := os.ReadFile(rel)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"github.com/kang-sw/devenv/internal/wsbootstrap"`) {
			t.Fatalf("%s must import shared wsbootstrap instead of duplicating version parsing", rel)
		}
		if strings.Contains(string(raw), "regexp.MustCompile") {
			t.Fatalf("%s still defines its own regex instead of using wsbootstrap", rel)
		}
	}
}

func bpWriteFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapDetect(t *testing.T) {
	cases := []struct {
		name  string
		setup func(top string)
		want  bool
	}{
		{"empty repo", func(string) {}, true},
		{"workflow doc", func(top string) { bpWriteFile(t, filepath.Join(top, "ai-docs", "WORKFLOW.md"), "x") }, false},
		{"agents without marker", func(top string) { bpWriteFile(t, filepath.Join(top, "AGENTS.md"), "# notes\n") }, true},
		{"agents with marker", func(top string) {
			bpWriteFile(t, filepath.Join(top, "AGENTS.md"), "# a\n<!--  Template Version: v0051 -->\n")
		}, false},
		{"marker with an unparsable value still counts", func(top string) {
			bpWriteFile(t, filepath.Join(top, "AGENTS.md"), "<!-- Template Version: vXX -->")
		}, false},
		{"unreadable agents is no prompt", func(top string) {
			if err := os.MkdirAll(filepath.Join(top, "AGENTS.md"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			top := t.TempDir()
			c.setup(top)
			var b bootstrapPrompt
			if got := b.detect(top); got != c.want {
				t.Fatalf("detect = %v, want %v", got, c.want)
			}
		})
	}
}

// TestBootstrapCheckTouchesTheDiskOnlyWhenItMust pins the Windows file-touch
// budget: a trusted cache answers without any disk access; WORKFLOW.md is
// statted first and AGENTS.md read only when it is missing; invalidation,
// a fresh ask, and the TTL are the only reasons to touch the disk again.
func TestBootstrapCheckTouchesTheDiskOnlyWhenItMust(t *testing.T) {
	var stats, reads int
	workflow := false
	clock := time.Unix(1000, 0)
	b := &bootstrapPrompt{
		exists:   func(string) bool { stats++; return workflow },
		readHead: func(string) ([]byte, error) { reads++; return []byte("# no marker"), nil },
		now:      func() time.Time { return clock },
	}
	for i := 0; i < 5; i++ {
		if !b.check("/p", "/p", 0, false) {
			t.Fatal("an empty repo must read as unbootstrapped")
		}
	}
	if stats != 1 || reads != 1 {
		t.Fatalf("5 cached checks touched the disk %d stats, %d reads; want 1 and 1", stats, reads)
	}
	workflow = true
	if !b.check("/p", "/p", 0, false) || stats != 1 {
		t.Fatalf("a cached answer must hold until invalidated (stats=%d)", stats)
	}
	b.invalidate("/p")
	if b.check("/p", "/p", 0, false) || stats != 2 || reads != 2 {
		t.Fatalf("after invalidate: stats=%d reads=%d; want 2 stats and 2 reads", stats, reads)
	}
	workflow = false
	if !b.check("/p", "/p", 0, true) || stats != 3 {
		t.Fatalf("a fresh ask must re-check (stats=%d)", stats)
	}
	b.check("/p", "/p", 0, false)
	clock = clock.Add(bootstrapCacheTTL + time.Second)
	b.check("/p", "/p", 0, false)
	if stats != 4 {
		t.Fatalf("the TTL backstop must re-check once (stats=%d)", stats)
	}
	b.check("/p", "/other", 0, false)
	if stats != 5 {
		t.Fatalf("a changed top level must re-check (stats=%d)", stats)
	}

	// A plain folder pays the same budget through the daemon: no git watcher
	// notification arrives for it, so only a fresh ask (or the TTL) re-checks.
	t.Run("plain folder", func(t *testing.T) {
		pb := startPlainBootstrapFixture(t)
		var pstats, preads int
		pb.d.bootstrap.mu.Lock()
		pb.d.bootstrap.exists = func(string) bool { pstats++; return false }
		pb.d.bootstrap.readHead = func(string) ([]byte, error) { preads++; return []byte("# no marker"), nil }
		pb.d.bootstrap.mu.Unlock()
		for i := 0; i < 5; i++ {
			if !pb.answer(t, "leadsession", "").Show {
				t.Fatal("an empty plain folder must see the prompt")
			}
		}
		if pstats != 1 || preads != 1 {
			t.Fatalf("5 cached plain answers touched the disk %d stats, %d reads; want 1 and 1", pstats, preads)
		}
		if !pb.answer(t, "leadsession", "?fresh=1").Show || pstats != 2 || preads != 2 {
			t.Fatalf("a fresh ask must re-check (stats=%d reads=%d)", pstats, preads)
		}
	})
}

type bootstrapMetaHost struct {
	AgentHost
	meta  AgentSessionMeta
	found bool
}

func (h bootstrapMetaHost) SessionMeta(string) (AgentSessionMeta, bool) { return h.meta, h.found }

func TestBootstrapLeadSessionGate(t *testing.T) {
	now := time.Now()
	hosted := Registration{ReplyID: "lead", Project: "/p", Hosted: true}
	lead := AgentSessionMeta{Hosted: true}
	cases := []struct {
		name      string
		s         Session
		agents    AgentHost
		cardBound func(string) bool
		want      bool
	}{
		{"active hosted lead", Session{Registration: hosted}, nil, nil, true},
		{"lead per runner", Session{Registration: hosted}, bootstrapMetaHost{meta: lead, found: true}, nil, true},
		{"external session", Session{Registration: Registration{ReplyID: "x", Project: "/p"}}, nil, nil, false},
		{"no project", Session{Registration: Registration{ReplyID: "x", Hosted: true}}, nil, nil, false},
		{"ended", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, EndedAt: "2026-01-01T00:00:00Z"}}, nil, nil, false},
		{"archived", Session{Registration: hosted, Hidden: true}, nil, nil, false},
		{"stopped", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true, HostExitReason: "crash"}}, nil, nil, false},
		{"stopped with a stop time", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true, HostStoppedAt: "2026-01-01T00:00:00Z"}}, nil, nil, false},
		{"never launched (asleep)", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true}}, nil, nil, true},
		{"never launched, lead per runner", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true}}, bootstrapMetaHost{meta: lead, found: true}, nil, true},
		{"idle-slept (asleep)", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true, HostExitReason: "stop"}}, nil, nil, true},
		{"killed (asleep)", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true, HostExitReason: "killed"}}, nil, nil, true},
		{"asleep but archived", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true}, Hidden: true}, nil, nil, false},
		{"asleep but ended", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true, EndedAt: "2026-01-01T00:00:00Z"}}, nil, nil, false},
		{"asleep child", Session{Registration: Registration{ReplyID: "x", Project: "/p", Hosted: true, HostStopped: true}}, bootstrapMetaHost{meta: AgentSessionMeta{Hosted: true, IsChild: true}, found: true}, nil, false},
		{"child", Session{Registration: hosted}, bootstrapMetaHost{meta: AgentSessionMeta{Hosted: true, IsChild: true}, found: true}, nil, false},
		{"companion", Session{Registration: hosted}, bootstrapMetaHost{meta: AgentSessionMeta{Hosted: true, IsCompanion: true}, found: true}, nil, false},
		{"closed", Session{Registration: hosted}, bootstrapMetaHost{meta: AgentSessionMeta{Hosted: true, Closed: true}, found: true}, nil, false},
		{"not a lead per runner", Session{Registration: hosted}, bootstrapMetaHost{meta: AgentSessionMeta{}, found: true}, nil, false},
		{"unknown to the runner", Session{Registration: hosted}, bootstrapMetaHost{found: false}, nil, false},
		{"card-bound worker", Session{Registration: hosted}, nil, func(string) bool { return true }, false},
	}
	for _, c := range cases {
		if got := bootstrapLeadSession(c.s, c.agents, c.cardBound, now); got != c.want {
			t.Errorf("%s: gate = %v, want %v", c.name, got, c.want)
		}
	}
}

// bootstrapFixture is a page fixture with one active hosted lead whose repo
// root is a temp dir the stubbed git read reports as its top level.
type bootstrapFixture struct {
	*pageFixture
	top   string
	state string
}

func startBootstrapFixture(t *testing.T) *bootstrapFixture {
	t.Helper()
	return startBootstrapFixtureAt(t, t.TempDir(), gitOK)
}

// startPlainBootstrapFixture is a fixture whose session folder is a temp dir
// outside any repository that wsstate resolves as a plain folder, with Git's
// explicit non-repository badge. It skips where the temp dir sits inside a repo.
func startPlainBootstrapFixture(t *testing.T) *bootstrapFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	top := wstestutil.CanonicalTempDir(t)
	if !wsstate.IsPlainFolder(nil, top) {
		t.Skip("temp dir does not resolve as a plain folder here")
	}
	return startBootstrapFixtureAt(t, top, gitNoRepo)
}

func startBootstrapFixtureAt(t *testing.T, top, state string, extra ...func(*DaemonOptions)) *bootstrapFixture {
	t.Helper()
	b := &bootstrapFixture{top: top, state: state}
	options := append([]func(*DaemonOptions){func(o *DaemonOptions) {
		o.noGitBadge = false
		o.gitRead = func(root string) GitBadge {
			// Only a readable repository reports a top level; a failed read here
			// is a real failure, not an unborn HEAD (which would keep one).
			top := b.top
			if b.state != gitOK {
				top = ""
			}
			return GitBadge{State: b.state, Root: root, TopLevel: top, Repo: wslive.Repo{Branch: "main"}}
		}
		// This fixture's hosted lead carries only stub registration metadata
		// (no wsmeta record), so seed the committed 0.56 floor through the
		// production floor writer: the daemon then starts as a post-cutover
		// compatible restart instead of a first-crossing candidate that the
		// fail-closed holder-cutover preflight would refuse.
		if err := updateMinorFloor(o.Dir, "0.56.0", MinorVersion{}, false, false); err != nil {
			t.Fatal(err)
		}
		writeTestReg(t, o.Dir, Registration{
			ReplyID: "leadsession", Project: b.top, Harness: "codex", Hosted: true,
			RegisteredAt: time.Now().UTC().Format(time.RFC3339), HeartbeatAt: time.Now().UTC().Format(time.RFC3339),
		})
	}}, extra...)
	f := startPageFixture(t, options...)
	b.pageFixture = f
	waitFor(t, "the hosted lead to be indexed", func() bool { _, ok := f.d.Index().Session("leadsession"); return ok })
	release := f.d.git.watch(b.top)
	t.Cleanup(release)
	waitFor(t, "the git badge read", func() bool {
		badge := f.d.git.badge(b.top)
		return badge != nil && badge.State != gitPending
	})
	return b
}

func (b *bootstrapFixture) answer(t *testing.T, id, query string) bootstrapAnswer {
	t.Helper()
	code, raw := get(t, b.base+"/s/"+id+"/bootstrap-prompt"+query)
	if code != http.StatusOK {
		t.Fatalf("GET bootstrap-prompt = %d: %s", code, raw)
	}
	var a bootstrapAnswer
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatalf("answer %q: %v", raw, err)
	}
	return a
}

func (b *bootstrapFixture) commands(t *testing.T, names ...string) {
	t.Helper()
	var cmds []wslive.SlashCommand
	for _, n := range names {
		cmds = append(cmds, wslive.SlashCommand{Name: n, Source: "playbook"})
	}
	writeSnapshot(t, b.dir, "leadsession", &wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}, Commands: cmds})
}

// TestBootstrapPromptDispatchModes: a harness that lists the lead-bootstrap
// playbook command gets the command; one that lists none (Codex) or lists
// others gets a plain, non-slash message that names the playbook.
func TestBootstrapPromptDispatchModes(t *testing.T) {
	b := startBootstrapFixture(t)
	a := b.answer(t, "leadsession", "?fresh=1")
	if !a.Show || a.Mode != "message" || a.Command != "" || strings.HasPrefix(strings.TrimSpace(a.Message), "/") || !strings.Contains(a.Message, `playbook.read(name: "lead-bootstrap")`) {
		t.Fatalf("no command list (Codex) = %+v, want the plain playbook message", a)
	}
	b.commands(t, "compact", "other-playbook")
	if a := b.answer(t, "leadsession", "?fresh=1"); !a.Show || a.Mode != "message" {
		t.Fatalf("a list without lead-bootstrap = %+v, want message", a)
	}
	b.commands(t, "compact", "lead-bootstrap")
	if a := b.answer(t, "leadsession", "?fresh=1"); !a.Show || a.Mode != "command" || a.Command != "lead-bootstrap" || a.Message != "" {
		t.Fatalf("a list with lead-bootstrap = %+v, want the command", a)
	}
}

func TestBootstrapPromptVisibilityGate(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated asynchronous Git badge refreshes")
	}

	b := startBootstrapFixture(t)
	if a := b.answer(t, "leadsession", ""); !a.Show {
		t.Fatalf("an unbootstrapped hosted lead must see the prompt, got %+v", a)
	}
	if a := b.answer(t, "boardsession", ""); a.Show {
		t.Fatalf("an external (non-hosted) session must not see it, got %+v", a)
	}
	if a := b.answer(t, "nosuchsession", ""); a.Show {
		t.Fatalf("an unknown session must not see it, got %+v", a)
	}
	// Git's explicit no-repository badge shows the card exactly where wsstate
	// also resolves the folder as plain; elsewhere (a temp dir inside a repo)
	// it shows nothing.
	b.state = gitNoRepo
	b.d.git.refresh(b.top)
	waitFor(t, "the non-git read", func() bool { return b.d.git.badge(b.top).State == gitNoRepo })
	if got, want := b.answer(t, "leadsession", "").Show, wsstate.IsPlainFolder(nil, b.top); got != want {
		t.Fatalf("no-repository badge: card shown = %v, want %v (plain folder = %v)", got, want, want)
	}
	for _, state := range []string{gitPending, gitFailed} {
		b.state = state
		b.d.git.refresh(b.top)
		waitFor(t, state+" read", func() bool { return b.d.git.badge(b.top).State == state })
		if a := b.answer(t, "leadsession", "?fresh=1"); a.Show {
			t.Fatalf("a %s badge must not see it, got %+v", state, a)
		}
	}
}

// TestBootstrapPromptShowsInPlainFolder: a plain folder (Git's explicit
// non-repository badge plus wsstate's plain resolution) sees the card until
// bootstrapped; gitPending and gitFailed show nothing.
func TestBootstrapPromptShowsInPlainFolder(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated asynchronous Git badge refreshes")
	}

	b := startPlainBootstrapFixture(t)
	if a := b.answer(t, "leadsession", ""); !a.Show || a.Mode != "message" || a.Message != bootstrapFallbackText {
		t.Fatalf("a plain folder must see the prompt, got %+v", a)
	}
	bpWriteFile(t, filepath.Join(b.top, "ai-docs", "WORKFLOW.md"), "bootstrapped")
	if a := b.answer(t, "leadsession", "?fresh=1"); a.Show {
		t.Fatalf("a bootstrapped plain folder must hide the prompt, got %+v", a)
	}
	if err := os.Remove(filepath.Join(b.top, "ai-docs", "WORKFLOW.md")); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{gitPending, gitFailed} {
		b.state = state
		b.d.git.refresh(b.top)
		waitFor(t, state+" read", func() bool { return b.d.git.badge(b.top).State == state })
		if a := b.answer(t, "leadsession", "?fresh=1"); a.Show {
			t.Fatalf("a plain folder with a %s badge must not see it, got %+v", state, a)
		}
	}
}

// TestBootstrapPromptAutoHides: a bootstrapped repo hides the card, but only
// after the daemon's cache drops (a git change notification or a fresh ask);
// until then no file is touched.
func TestBootstrapPromptAutoHides(t *testing.T) {
	b := startBootstrapFixture(t)
	if !b.answer(t, "leadsession", "").Show {
		t.Fatal("want the prompt before bootstrap")
	}
	bpWriteFile(t, filepath.Join(b.top, "ai-docs", "WORKFLOW.md"), "bootstrapped")
	if !b.answer(t, "leadsession", "").Show {
		t.Fatal("the cached answer must hold until the cache drops: no disk touch per request")
	}
	b.d.bootstrap.invalidate(b.top) // what the git watcher's change notification does
	if b.answer(t, "leadsession", "").Show {
		t.Fatal("a bootstrapped repo must hide the prompt after invalidation")
	}
	if err := os.Remove(filepath.Join(b.top, "ai-docs", "WORKFLOW.md")); err != nil {
		t.Fatal(err)
	}
	if b.answer(t, "leadsession", "").Show {
		t.Fatal("still cached as bootstrapped")
	}
	if !b.answer(t, "leadsession", "?fresh=1").Show {
		t.Fatal("a fresh ask must see the missing workflow again")
	}
}

// TestBootstrapPromptShowsForWakeableLeads: a hosted lead with no process yet
// (CreateLead registers it lazily: HostStopped with no exit metadata) or one
// idle-slept is still a live lead whose first message wakes it, so the card
// shows and the dismissal is accepted. A stopped, ended, or external session
// still gets neither. Before its first turn a lead has no command list, so the
// start is the plain message, which wakes the process like any first message.
func TestBootstrapPromptShowsForWakeableLeads(t *testing.T) {
	b := startBootstrapFixture(t)
	nowRFC := time.Now().UTC().Format(time.RFC3339)
	zero := 0
	base := func(id string) Registration {
		return Registration{ReplyID: id, Project: b.top, Harness: "codex", Hosted: true, HostStopped: true,
			RegisteredAt: nowRFC, HeartbeatAt: nowRFC}
	}
	never := base("neverlaunched")
	slept := base("idleslept")
	slept.HostExitReason = "stop"
	crashed := base("crashedlead")
	crashed.HostExitReason = "crash"
	exited := base("exitedlead")
	exited.HostExitCode = &zero
	stoppedAt := base("stoppedatlead")
	stoppedAt.HostStoppedAt = nowRFC
	ended := base("endedlead")
	ended.EndedAt = nowRFC
	external := Registration{ReplyID: "externalwake", Project: b.top, Harness: "codex", RegisteredAt: nowRFC, HeartbeatAt: nowRFC}
	archived := base("archivedlead")
	for _, r := range []Registration{never, slept, crashed, exited, stoppedAt, ended, external, archived} {
		writeTestReg(t, b.dir, r)
	}
	if err := WriteSessionHidden(b.dir, "archivedlead", true); err != nil {
		t.Fatal(err)
	}
	b.d.Index().Refresh()
	for _, id := range []string{"neverlaunched", "idleslept", "crashedlead", "exitedlead", "stoppedatlead", "endedlead", "externalwake", "archivedlead"} {
		id := id
		waitFor(t, "session "+id+" to be indexed", func() bool { _, ok := b.d.Index().Session(id); return ok })
	}
	for _, id := range []string{"neverlaunched", "idleslept"} {
		if a := b.answer(t, id, "?fresh=1"); !a.Show || a.Mode != "message" || a.Message != bootstrapFallbackText {
			t.Fatalf("%s: answer = %+v, want the plain start message", id, a)
		}
	}
	for _, id := range []string{"crashedlead", "exitedlead", "stoppedatlead", "endedlead", "externalwake", "archivedlead"} {
		if a := b.answer(t, id, "?fresh=1"); a.Show {
			t.Fatalf("%s: answer = %+v, want hidden", id, a)
		}
		if code, _, raw := postJSON(t, b.base+"/s/"+id+"/bootstrap-prompt/dismiss", b.base, `{}`); code != http.StatusForbidden {
			t.Fatalf("%s: dismiss = %d, want 403: %s", id, code, raw)
		}
	}
	if len(b.d.bootstrap.dismissed) != 0 {
		t.Fatalf("a refused dismissal was stored: %v", b.d.bootstrap.dismissed)
	}
	if code, _, raw := postJSON(t, b.base+"/s/neverlaunched/bootstrap-prompt/dismiss", b.base, `{}`); code != http.StatusOK {
		t.Fatalf("never-launched lead dismiss = %d: %s", code, raw)
	}
	if a := b.answer(t, "idleslept", "?fresh=1"); a.Show {
		t.Fatalf("the repo dismissal must hide the prompt for its other sessions, got %+v", a)
	}
}

func TestBootstrapPromptDismissalPersistsPerRepo(t *testing.T) {
	b := startBootstrapFixture(t)
	url := b.base + "/s/leadsession/bootstrap-prompt/dismiss"
	if code, _, _ := postJSON(t, url, "http://evil.example", `{}`); code != http.StatusForbidden {
		t.Fatalf("cross-origin dismiss = %d, want 403", code)
	}
	if b.answer(t, "leadsession", "").Show == false {
		t.Fatal("a refused dismissal must not hide the prompt")
	}
	if code, _, raw := postJSON(t, b.base+"/s/nosuchsession/bootstrap-prompt/dismiss", b.base, `{}`); code != http.StatusNotFound {
		t.Fatalf("dismiss of an unknown session = %d: %s", code, raw)
	}
	// A session that is no active hosted lead (an external one) cannot persist
	// a repository-wide dismissal.
	writeTestReg(t, b.dir, Registration{ReplyID: "externalsess", Project: b.top, Harness: "codex",
		RegisteredAt: time.Now().UTC().Format(time.RFC3339), HeartbeatAt: time.Now().UTC().Format(time.RFC3339)})
	b.d.Index().Refresh()
	waitFor(t, "the external session to be indexed", func() bool { _, ok := b.d.Index().Session("externalsess"); return ok })
	if code, _, raw := postJSON(t, b.base+"/s/externalsess/bootstrap-prompt/dismiss", b.base, `{}`); code != http.StatusForbidden {
		t.Fatalf("dismiss from a non-lead session = %d: %s", code, raw)
	}
	if len(b.d.bootstrap.dismissed) != 0 {
		t.Fatalf("a refused dismissal was stored: %v", b.d.bootstrap.dismissed)
	}
	before, _ := os.ReadDir(b.top)
	if code, _, raw := postJSON(t, url, b.base, `{}`); code != http.StatusOK {
		t.Fatalf("dismiss = %d: %s", code, raw)
	}
	if a := b.answer(t, "leadsession", "?fresh=1"); a.Show {
		t.Fatalf("a dismissed repo must not see the prompt, got %+v", a)
	}
	if after, _ := os.ReadDir(b.top); len(after) != len(before) {
		t.Fatalf("dismissal wrote into the repository: %d entries before, %d after", len(before), len(after))
	}
	key := canonRepoKey(b.top)
	if _, ok := b.d.bootstrap.dismissed[key]; !ok {
		t.Fatalf("dismissals = %v, want key %q", b.d.bootstrap.dismissed, key)
	}
	if b.d.meta == nil {
		t.Skip("daemon runs without the wsmeta store")
	}
	snap, err := b.d.meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.BootstrapDismissals[key]; !ok {
		t.Fatalf("the wsmeta store holds %v, want key %q", snap.BootstrapDismissals, key)
	}
	var fresh bootstrapPrompt
	fresh.load(snap.BootstrapDismissals, snap.BootstrapStaleDismissals)
	if !fresh.isDismissed(key) {
		t.Fatal("a restarted daemon must load the dismissal")
	}
}

// A plain folder dismisses under a namespaced path-hash key that no Git
// common-dir key can equal, and the dismissal is persisted like a Git one.
func TestBootstrapPromptDismissalPersistsForPlainFolder(t *testing.T) {
	b := startPlainBootstrapFixture(t)
	url := b.base + "/s/leadsession/bootstrap-prompt/dismiss"
	if !b.answer(t, "leadsession", "").Show {
		t.Fatal("a plain folder must see the prompt before a dismissal")
	}
	before, _ := os.ReadDir(b.top)
	if code, _, raw := postJSON(t, url, b.base, `{}`); code != http.StatusOK {
		t.Fatalf("dismiss in a plain folder = %d: %s", code, raw)
	}
	if a := b.answer(t, "leadsession", "?fresh=1"); a.Show {
		t.Fatalf("a dismissed plain folder must not see the prompt, got %+v", a)
	}
	if after, _ := os.ReadDir(b.top); len(after) != len(before) {
		t.Fatalf("dismissal wrote into the folder: %d entries before, %d after", len(before), len(after))
	}
	key := bootstrapPlainKey(b.top)
	if !strings.HasPrefix(key, bootstrapPlainKeyPrefix) || len(key) == len(bootstrapPlainKeyPrefix) {
		t.Fatalf("plain key = %q, want a %q-namespaced key", key, bootstrapPlainKeyPrefix)
	}
	if key == canonRepoKey(b.top) || filepath.IsAbs(key) {
		t.Fatalf("plain key %q collides with the Git key space", key)
	}
	if _, ok := b.d.bootstrap.dismissed[key]; !ok || len(b.d.bootstrap.dismissed) != 1 {
		t.Fatalf("dismissals = %v, want only %q", b.d.bootstrap.dismissed, key)
	}
	if b.d.meta == nil {
		t.Skip("daemon runs without the wsmeta store")
	}
	snap, err := b.d.meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := snap.BootstrapDismissals[key]; !ok {
		t.Fatalf("the wsmeta store holds %v, want key %q", snap.BootstrapDismissals, key)
	}
	var fresh bootstrapPrompt
	fresh.load(snap.BootstrapDismissals, snap.BootstrapStaleDismissals)
	if !fresh.isDismissed(key) {
		t.Fatal("a restarted daemon must load the plain dismissal")
	}
}

// TestBootstrapDismissRefusesCrossSiteAndLANViewers: the persisted dismissal
// is a write route, so it carries the same gates as the other write routes.
func TestBootstrapDismissRefusesCrossSiteAndLANViewers(t *testing.T) {
	b := startBootstrapFixture(t)
	send := func(remote, host, site string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://"+host+"/s/leadsession/bootstrap-prompt/dismiss", strings.NewReader(`{}`))
		req.RemoteAddr = remote
		req.Header.Set("Origin", "http://"+host)
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		b.d.handleBootstrapDismiss(rec, req, "leadsession")
		return rec
	}
	if rec := send("127.0.0.1:5000", "127.0.0.1:8080", "cross-site"); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site dismiss = %d, want 403", rec.Code)
	}
	if rec := send("192.168.1.5:5000", "192.168.1.2:8080", "same-origin"); rec.Code != http.StatusNotFound {
		t.Fatalf("LAN viewer dismiss = %d, want 404 (as the other local-only write routes)", rec.Code)
	}
	if len(b.d.bootstrap.dismissed) != 0 {
		t.Fatalf("a refused dismissal was stored: %v", b.d.bootstrap.dismissed)
	}
	if rec := send("127.0.0.1:5000", "127.0.0.1:8080", "same-origin"); rec.Code != http.StatusOK {
		t.Fatalf("local same-origin dismiss = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestBootstrapRepoKeyPrefersGitCommonDir(t *testing.T) {
	common, top := t.TempDir(), t.TempDir()
	if got := bootstrapRepoKey(Registration{GitCommonDir: common}, top); got != canonRepoKey(common) {
		t.Fatalf("key = %q, want the common dir's", got)
	}
	if got := bootstrapRepoKey(Registration{}, top); got != canonRepoKey(top) {
		t.Fatalf("key = %q, want the top level's", got)
	}
	if bootstrapRepoKey(Registration{}, "") != "" {
		t.Fatal("no path must give no key")
	}
	rel := bootstrapRepoKey(Registration{GitCommonDir: ".git"}, top)
	if want := canonRepoKey(filepath.Join(top, ".git")); rel != want {
		t.Fatalf("relative common dir key = %q, want %q (resolved against the top level)", rel, want)
	}
	if got := bootstrapRepoKey(Registration{GitCommonDir: common + string(filepath.Separator) + "." + string(filepath.Separator)}, top); got != canonRepoKey(common) {
		t.Fatalf("unclean common dir key = %q, want the cleaned %q", got, canonRepoKey(common))
	}
	// Without a registered common dir a linked worktree still keys by its main
	// repository's .git, so sibling worktrees share one dismissal.
	main := t.TempDir()
	if err := os.MkdirAll(filepath.Join(main, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	wt := t.TempDir()
	bpWriteFile(t, filepath.Join(wt, ".git"), "gitdir: "+filepath.Join(main, ".git", "worktrees", "wt")+"\n")
	bpWriteFile(t, filepath.Join(main, ".git", "worktrees", "wt", "commondir"), "../..\n")
	if got, want := bootstrapRepoKey(Registration{Project: wt}, wt), canonRepoKey(filepath.Join(main, ".git")); got != want {
		t.Fatalf("worktree key without a common dir = %q, want %q", got, want)
	}
	if got, want := bootstrapRepoKey(Registration{Project: main}, main), canonRepoKey(filepath.Join(main, ".git")); got != want {
		t.Fatalf("main repo key without a common dir = %q, want %q", got, want)
	}
}

// TestBootstrapCheckDistrustsAStaleBadgeAndAnInvalidatedInflightRead pins the
// two cache holes: a badge re-read since the cached check (a bootstrap that
// left the badge text unchanged) drops the entry without a fresh ask, and a
// check whose disk read raced an invalidation is not cached.
func TestBootstrapCheckDistrustsAStaleBadgeAndAnInvalidatedInflightRead(t *testing.T) {
	var stats int
	workflow := false
	b := &bootstrapPrompt{
		exists:   func(string) bool { stats++; return workflow },
		readHead: func(string) ([]byte, error) { return []byte("# no marker"), nil },
		now:      func() time.Time { return time.Unix(1000, 0) },
	}
	if !b.check("/p", "/p", 10, false) || !b.check("/p", "/p", 10, false) || stats != 1 {
		t.Fatalf("an unchanged badge must hit the cache (stats=%d)", stats)
	}
	workflow = true // bootstrapped and committed: the badge text did not change
	if !b.check("/p", "/p", 10, false) || stats != 1 {
		t.Fatalf("same badge read, no touch (stats=%d)", stats)
	}
	if b.check("/p", "/p", 11, false) || stats != 2 {
		t.Fatalf("an advanced badge read must re-check (stats=%d)", stats)
	}

	// An invalidation landing while the disk is being read.
	workflow = false
	b.invalidate("/q")
	b.exists = func(string) bool {
		stats++
		b.invalidate("/q") // the watcher's change lands mid-check
		return false
	}
	if !b.check("/q", "/q", 1, false) {
		t.Fatal("the racing check still answers from what it read")
	}
	if _, cached := b.checked[gitKey("/q")]; cached {
		t.Fatal("a check that raced an invalidation must not be cached")
	}
	before := stats
	b.exists = func(string) bool { stats++; return true }
	if b.check("/q", "/q", 1, false) || stats != before+1 {
		t.Fatalf("the next request must re-read the disk and see the bootstrap (stats=%d, before=%d)", stats, before)
	}
}

func TestBootstrapClosedMetadataFallback(t *testing.T) {
	host := &stubRecordOnlyAgentHost{records: map[string]AgentRecordSnapshot{}}
	for _, s := range closedLifecycleSessions(testNow, "/project") {
		host.records[s.ReplyID] = AgentRecordSnapshot{Lead: true, ClosedAt: stampFor(testNow)}
		if bootstrapLeadSession(s, host, nil, testNow) {
			t.Fatalf("bootstrap prompt admitted closed record: %s", s.ReplyID)
		}
	}
	open := Session{Registration: Registration{ReplyID: "openlead", Project: "/project", Hosted: true}}
	host.records[open.ReplyID] = AgentRecordSnapshot{Lead: true}
	if !bootstrapLeadSession(open, host, nil, testNow) {
		t.Fatal("record-only fallback refused open lead")
	}
}

func TestBootstrapStaleVersionDetectionAndZeroExtraIO(t *testing.T) {
	b := startBootstrapFixture(t)
	shipped := 52
	var readCount, statCount int
	b.d.bootstrap.mu.Lock()
	b.d.bootstrap.shippedVersion = func() (int, bool) { return shipped, true }
	origRead := readBootstrapHead
	b.d.bootstrap.readHead = func(p string) ([]byte, error) {
		readCount++
		return origRead(p)
	}
	b.d.bootstrap.exists = func(p string) bool {
		statCount++
		_, err := os.Stat(p)
		return err == nil
	}
	b.d.bootstrap.mu.Unlock()

	// Unbootstrapped repo reports kind="missing" and leaves versions nil/zero.
	a := b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindMissing || a.InstalledVersion != nil || a.ShippedVersion != 0 {
		t.Fatalf("missing repo answer = %+v, want Show=true Kind=missing nil InstalledVersion and 0 ShippedVersion", a)
	}

	// Bootstrapped repo with WORKFLOW.md + AGENTS.md v0050 (< v0052): fires stale card,
	// first in message mode (no commands) and then command mode ("lead-bootstrap"),
	// and cached repeat requests perform 0 extra disk reads or stats.
	bpWriteFile(t, filepath.Join(b.top, "ai-docs", "WORKFLOW.md"), "# Workflow\n")
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0050 -->\n")
	b.d.bootstrap.invalidate(b.top)
	readCount, statCount = 0, 0
	a = b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindStale || a.InstalledVersion == nil || *a.InstalledVersion != 50 || a.ShippedVersion != 52 || a.Mode != "message" || a.Message != bootstrapFallbackText {
		t.Fatalf("message-mode stale answer = %+v, want stale 50 -> 52 fallback message", a)
	}
	b.commands(t, bootstrapCommand)
	for i := 0; i < 5; i++ {
		a = b.answer(t, "leadsession", "")
		if !a.Show || a.Kind != bootstrapKindStale || a.InstalledVersion == nil || *a.InstalledVersion != 50 || a.ShippedVersion != 52 || a.Mode != "command" || a.Command != bootstrapCommand {
			t.Fatalf("iteration %d stale answer = %+v, want stale 50 -> 52 command lead-bootstrap", i, a)
		}
	}
	if readCount != 1 || statCount != 0 {
		t.Fatalf("stale cached answers did %d reads, %d stats; want 1 read (cache fill) and 0 WORKFLOW.md stats", readCount, statCount)
	}

	// Installed v0000 parses cleanly (matching internal/mcp) and is serialized explicitly (0 < 52).
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0000 -->\n")
	if a = b.answer(t, "leadsession", "?fresh=1"); !a.Show || a.Kind != bootstrapKindStale || a.InstalledVersion == nil || *a.InstalledVersion != 0 || a.ShippedVersion != 52 {
		t.Fatalf("installed v0000 answer = %+v, want stale 0 -> 52", a)
	}

	// Installed == shipped does NOT trigger.
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0052 -->\n")
	if a = b.answer(t, "leadsession", "?fresh=1"); a.Show {
		t.Fatalf("installed == shipped must not trigger, got %+v", a)
	}

	// Installed > shipped does NOT trigger.
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0055 -->\n")
	if a = b.answer(t, "leadsession", "?fresh=1"); a.Show {
		t.Fatalf("installed > shipped must not trigger, got %+v", a)
	}

	// Unparsable Template Version marker does NOT trigger stale card.
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: vNEXT -->\n")
	if a = b.answer(t, "leadsession", "?fresh=1"); a.Show {
		t.Fatalf("unparsable marker must not trigger stale card, got %+v", a)
	}
}

func TestBootstrapStaleAlarmOff(t *testing.T) {
	var alarmOff atomic.Bool
	alarmOff.Store(true)
	b := startBootstrapFixtureAt(t, t.TempDir(), gitOK, func(o *DaemonOptions) {
		o.Config = &ConfigBackend{
			LoadBootstrapAlarmOff: alarmOff.Load,
		}
	})
	b.d.bootstrap.mu.Lock()
	b.d.bootstrap.shippedVersion = func() (int, bool) { return 52, true }
	b.d.bootstrap.mu.Unlock()

	b.d.loadBootstrapAlarm()

	// Unbootstrapped repo STILL shows when bootstrap_alarm == "off".
	a := b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindMissing {
		t.Fatalf("missing repo must ignore bootstrap_alarm=off, got %+v", a)
	}

	// Stale repo is suppressed when bootstrap_alarm == "off", and surfaces when flipped back "on".
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0050 -->\n")
	b.d.bootstrap.invalidate(b.top)
	if a = b.answer(t, "leadsession", ""); a.Show {
		t.Fatalf("stale prompt must be suppressed when bootstrap_alarm == off, got %+v", a)
	}
	alarmOff.Store(false)
	b.d.loadBootstrapAlarm()
	a = b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindStale || a.InstalledVersion == nil || *a.InstalledVersion != 50 || a.ShippedVersion != 52 {
		t.Fatalf("stale prompt after reloading bootstrap_alarm=on = %+v, want stale 50 -> 52", a)
	}
}

func TestBootstrapStaleDismissalVersionScoped(t *testing.T) {
	b := startBootstrapFixture(t)
	shipped := 52
	b.d.bootstrap.mu.Lock()
	b.d.bootstrap.shippedVersion = func() (int, bool) { return shipped, true }
	b.d.bootstrap.mu.Unlock()
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0050 -->\n")

	a := b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindStale || a.ShippedVersion != 52 {
		t.Fatalf("initial stale answer = %+v, want stale v0052", a)
	}
	dismissURL := b.base + "/s/leadsession/bootstrap-prompt/dismiss"
	if code, _, raw := postJSON(t, dismissURL, b.base, `{"kind":"stale","shipped_version":52}`); code != http.StatusOK {
		t.Fatalf("dismiss stale v0052 = %d: %s", code, raw)
	}
	if a = b.answer(t, "leadsession", ""); a.Show {
		t.Fatalf("dismissed stale v0052 must stay hidden, got %+v", a)
	}

	// Dismissing v0052 must NOT suppress missing-bootstrap if AGENTS.md disappears later,
	// and when shipped advances to v0053, stale modal reappears cleanly.
	shipped = 53
	a = b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindStale || a.InstalledVersion == nil || *a.InstalledVersion != 50 || a.ShippedVersion != 53 {
		t.Fatalf("after shipped upgrade to v0053, answer = %+v, want stale 50 -> 53", a)
	}

	if b.d.meta != nil {
		snap, err := b.d.meta.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var reloaded bootstrapPrompt
		reloaded.load(snap.BootstrapDismissals, snap.BootstrapStaleDismissals)
		key := canonRepoKey(b.top)
		if !reloaded.isStaleDismissed(key, 52) {
			t.Fatal("reloaded daemon must remember v0052 stale dismissal")
		}
		if reloaded.isStaleDismissed(key, 53) {
			t.Fatal("reloaded daemon must not treat v0052 dismissal as covering v0053")
		}
		if reloaded.isDismissed(key) {
			t.Fatal("stale dismissal must not mark missing-bootstrap dismissed")
		}
	}
}

func TestBootstrapStaleZeroIOUnderDevCheckout(t *testing.T) {
	devRoot := t.TempDir()
	tmplPath := filepath.Join(devRoot, "agents-plugin-wsflow", "skills", "lead-bootstrap", "AGENTS.template.md")
	bpWriteFile(t, tmplPath, "# Template\n\n<!-- Template Version: v0052 -->\n")
	t.Setenv("WS_RSRC_DEV_CHECKOUT", devRoot)

	b := startBootstrapFixture(t)
	bpWriteFile(t, filepath.Join(b.top, "AGENTS.md"), "# Root\n\n<!-- Template Version: v0050 -->\n")

	// First check populates both the AGENTS.md check cache and the dev-checkout shipped cache.
	a := b.answer(t, "leadsession", "")
	if !a.Show || a.Kind != bootstrapKindStale || a.ShippedVersion != 52 {
		t.Fatalf("initial dev-checkout stale answer = %+v, want stale v0052", a)
	}

	// Remove AGENTS.template.md on disk; repeated non-fresh calls must perform 0 disk I/O
	// and continue serving cached v0052 until ?fresh=1 or TTL expiry.
	if err := os.Remove(tmplPath); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		a = b.answer(t, "leadsession", "")
		if !a.Show || a.Kind != bootstrapKindStale || a.ShippedVersion != 52 {
			t.Fatalf("cached dev-checkout call %d = %+v, want cached v0052 without reading deleted template", i, a)
		}
	}

	// Write updated template and verify ?fresh=1 picks up v0054 cleanly.
	bpWriteFile(t, tmplPath, "# Template\n\n<!-- Template Version: v0054 -->\n")
	a = b.answer(t, "leadsession", "?fresh=1")
	if !a.Show || a.Kind != bootstrapKindStale || a.ShippedVersion != 54 {
		t.Fatalf("fresh dev-checkout call = %+v, want updated v0054", a)
	}
}
