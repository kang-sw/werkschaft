package wsdashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestBootstrapMarkerMatchesMCP(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "mcp", "bootstrap_alarm.go"))
	if err != nil {
		t.Fatal(err)
	}
	want := "templateVersionMarker = regexp.MustCompile(`" + bootstrapMarker.String() + "`)"
	if !strings.Contains(string(raw), want) {
		t.Fatalf("internal/mcp/bootstrap_alarm.go no longer holds %q: keep wsdashboard's bootstrapMarker equal to it", want)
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
		if !b.check("/p", "/p", false) {
			t.Fatal("an empty repo must read as unbootstrapped")
		}
	}
	if stats != 1 || reads != 1 {
		t.Fatalf("5 cached checks touched the disk %d stats, %d reads; want 1 and 1", stats, reads)
	}
	workflow = true
	if !b.check("/p", "/p", false) || stats != 1 {
		t.Fatalf("a cached answer must hold until invalidated (stats=%d)", stats)
	}
	b.invalidate("/p")
	if b.check("/p", "/p", false) || stats != 2 || reads != 1 {
		t.Fatalf("after invalidate: stats=%d reads=%d; WORKFLOW.md present must not read AGENTS.md", stats, reads)
	}
	workflow = false
	if !b.check("/p", "/p", true) || stats != 3 {
		t.Fatalf("a fresh ask must re-check (stats=%d)", stats)
	}
	b.check("/p", "/p", false)
	clock = clock.Add(bootstrapCacheTTL + time.Second)
	b.check("/p", "/p", false)
	if stats != 4 {
		t.Fatalf("the TTL backstop must re-check once (stats=%d)", stats)
	}
	b.check("/p", "/other", false)
	if stats != 5 {
		t.Fatalf("a changed top level must re-check (stats=%d)", stats)
	}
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
	b := &bootstrapFixture{top: t.TempDir(), state: gitOK}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.noGitBadge = false
		o.gitRead = func(root string) GitBadge {
			return GitBadge{State: b.state, Root: root, TopLevel: b.top, Repo: wslive.Repo{Branch: "main"}}
		}
		writeTestReg(t, o.Dir, Registration{
			ReplyID: "leadsession", Project: b.top, Harness: "codex", Hosted: true,
			RegisteredAt: time.Now().UTC().Format(time.RFC3339), HeartbeatAt: time.Now().UTC().Format(time.RFC3339),
		})
	})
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
	b.state = gitNoRepo
	b.d.git.refresh(b.top)
	waitFor(t, "the non-git read", func() bool { return b.d.git.badge(b.top).State == gitNoRepo })
	if a := b.answer(t, "leadsession", ""); a.Show {
		t.Fatalf("a non-git folder must not see it, got %+v", a)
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
	fresh.load(snap.BootstrapDismissals)
	if !fresh.isDismissed(key) {
		t.Fatal("a restarted daemon must load the dismissal")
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
}
