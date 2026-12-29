package wsagent

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// cwdRecordingKeys wraps the fake key store and records the cwd each
// WithCwd mint was asked to record, delegating to the plain fake mint so
// key generation and roots behave exactly as before.
type cwdRecordingKeys struct {
	*fakeKeys
	mu        sync.Mutex
	mintCwds  []string
	childCwds []string
}

func (k *cwdRecordingKeys) MintWithCwd(root, cwd string) (string, error) {
	k.mu.Lock()
	k.mintCwds = append(k.mintCwds, cwd)
	k.mu.Unlock()
	return k.fakeKeys.Mint(root)
}

func (k *cwdRecordingKeys) MintChildWithCwd(root, parentKey, cwd string) (string, error) {
	k.mu.Lock()
	k.childCwds = append(k.childCwds, cwd)
	k.mu.Unlock()
	return k.fakeKeys.MintChild(root, parentKey)
}

func (k *cwdRecordingKeys) EnsureWithCwd(root, key, cwd string) error {
	return k.fakeKeys.Ensure(root, key)
}

func (k *cwdRecordingKeys) recordedCwds() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := append([]string{}, k.mintCwds...)
	return append(out, k.childCwds...)
}

// TestRunnerCwdDistinctLaunchCwd pins the recording rule: only an absolute
// launch cwd differing from the root is recorded; same-root (including
// worktree-only), empty, and relative shapes record nothing.
func TestRunnerCwdDistinctLaunchCwd(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "root")
	sub := filepath.Join(root, "sub")

	cases := []struct {
		name, root, cwd, want string
	}{
		{"empty cwd", root, "", ""},
		{"same root", root, root, ""},
		{"trailing separator", root, root + string(filepath.Separator), ""},
		{"dot spelling", root, filepath.Join(root, "."), ""},
		{"subdirectory", root, sub, filepath.Clean(sub)},
		{"external", root, t.TempDir(), ""}, // placeholder replaced below
		{"relative", root, "sub", ""},
		{"blank", root, "  ", ""},
	}
	// The external case needs its own dir; build it outside the literal.
	external := t.TempDir()
	cases[5].want = filepath.Clean(external)
	cases[5].cwd = external
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := distinctLaunchCwd(tc.root, tc.cwd); got != tc.want {
				t.Fatalf("distinctLaunchCwd(%q, %q) = %q, want %q", tc.root, tc.cwd, got, tc.want)
			}
		})
	}
}

// TestRunnerCwdChildMintPassesWorkDir proves a spawned child whose launch
// cwd differs from its session root mints through the WithCwd form with
// that cwd, while same-root and omitted-cwd spawns record nothing (no
// synthesized binding).
func TestRunnerCwdChildMintPassesWorkDir(t *testing.T) {
	t.Parallel()
	rec := &cwdRecordingKeys{fakeKeys: &fakeKeys{}}
	h, _ := agentHarness(t, func(o *Options) { o.Keys = rec })
	sub := filepath.Join(h.root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	lead := h.leadCaller()

	spawn := func(req AgentSpawnRequest) string {
		t.Helper()
		before := len(rec.recordedCwds())
		id := h.agentSpawn(lead, req)
		got := rec.recordedCwds()
		if len(got) != before+1 {
			t.Fatalf("spawn %+v minted %d keys, want exactly 1 WithCwd mint (recorded %v)", req, len(got)-before, got)
		}
		return id
	}

	id := spawn(AgentSpawnRequest{Prompt: "sub", Tier: "small", Authority: "read-only", Cwd: sub})
	if got := rec.recordedCwds(); got[len(got)-1] != filepath.Clean(sub) {
		t.Fatalf("subdirectory spawn recorded cwd = %q, want %q", got[len(got)-1], sub)
	}
	if got := h.record(id).workDir(); got != sub {
		t.Fatalf("subdirectory child workDir = %q, want %q", got, sub)
	}

	id = spawn(AgentSpawnRequest{Prompt: "external", Tier: "small", Authority: "read-only", Cwd: external})
	if got := rec.recordedCwds(); got[len(got)-1] != filepath.Clean(external) {
		t.Fatalf("external spawn recorded cwd = %q, want %q", got[len(got)-1], external)
	}
	if got := h.record(id).workDir(); got != external {
		t.Fatalf("external child workDir = %q, want %q", got, external)
	}

	spawn(AgentSpawnRequest{Prompt: "same root", Tier: "small", Authority: "read-only", Cwd: h.root})
	if got := rec.recordedCwds(); got[len(got)-1] != "" {
		t.Fatalf("same-root spawn recorded cwd = %q, want empty (no synthesized binding)", got[len(got)-1])
	}

	spawn(AgentSpawnRequest{Prompt: "omitted cwd", Tier: "small", Authority: "read-only"})
	if got := rec.recordedCwds(); got[len(got)-1] != "" {
		t.Fatalf("omitted-cwd spawn recorded cwd = %q, want empty", got[len(got)-1])
	}
}

// TestRunnerCwdMintHelpersFallback proves the per-launch helpers prefer a
// store's WithCwd form (playbook, board sidecar, companion included) and
// fall back to the plain mint for stores without one, so existing fakes
// keep working unchanged.
func TestRunnerCwdMintHelpersFallback(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "root")
	sub := filepath.Join(root, "sub")

	// Playbook + board sidecar through a recording store.
	playbook := &cwdRecordingPlaybookKeys{}
	key, credential, err := mintPlaybookChildWithLaunchCwd(playbook, root, "parent-key", "worker", sub)
	if err != nil || key == "" || credential.Scope != "worker-scope" {
		t.Fatalf("mintPlaybookChildWithLaunchCwd = %q, %+v, %v", key, credential, err)
	}
	if playbook.playbookCwd != sub {
		t.Fatalf("playbook mint cwd = %q, want %q", playbook.playbookCwd, sub)
	}
	key, credential, err = mintBoardSidecarChildWithLaunchCwd(playbook, root, "parent-key", sub)
	if err != nil || key == "" || credential.Scope != "sidecar-scope" {
		t.Fatalf("mintBoardSidecarChildWithLaunchCwd = %q, %+v, %v", key, credential, err)
	}
	if playbook.sidecarCwd != sub {
		t.Fatalf("sidecar mint cwd = %q, want %q", playbook.sidecarCwd, sub)
	}

	// Plain fake stores (no WithCwd forms) mint exactly as before.
	plain := &fakeKeys{}
	if key, err := mintKeyWithLaunchCwd(plain, root, sub); err != nil || key == "" {
		t.Fatalf("mintKeyWithLaunchCwd fallback = %q, %v", key, err)
	}
	if key, err := mintChildKeyWithLaunchCwd(plain, root, "parent-key", sub); err != nil || key == "" {
		t.Fatalf("mintChildKeyWithLaunchCwd fallback = %q, %v", key, err)
	}
	leads := &fakeLeadKeys{}
	if key, err := mintLeadWithLaunchCwd(leads, root, ""); err != nil || key == "" {
		t.Fatalf("mintLeadWithLaunchCwd fallback = %q, %v", key, err)
	}
	if err := ensureLeadWithLaunchCwd(leads, root, "lead-key-1", ""); err != nil {
		t.Fatalf("ensureLeadWithLaunchCwd fallback: %v", err)
	}
	companion := &fakeCompanionLeadKeys{}
	if key, err := mintCompanionLeadWithLaunchCwd(companion, root, "companion-body", ""); err != nil || key == "" {
		t.Fatalf("mintCompanionLeadWithLaunchCwd fallback = %q, %v", key, err)
	}
}

type cwdRecordingPlaybookKeys struct {
	playbookCwd string
	sidecarCwd  string
}

func (k *cwdRecordingPlaybookKeys) MintPlaybookChild(root, parentKey, role string) (string, PlaybookCredential, error) {
	return "plain-playbook-key", PlaybookCredential{Scope: "plain"}, nil
}

func (k *cwdRecordingPlaybookKeys) EnsurePlaybookChild(root, key string, credential PlaybookCredential) error {
	return nil
}

func (k *cwdRecordingPlaybookKeys) MintBoardSidecarChild(root, parentKey string) (string, PlaybookCredential, error) {
	return "plain-sidecar-key", PlaybookCredential{Scope: "plain"}, nil
}

func (k *cwdRecordingPlaybookKeys) MintPlaybookChildWithCwd(root, parentKey, role, cwd string) (string, PlaybookCredential, error) {
	k.playbookCwd = cwd
	return "cwd-playbook-key", PlaybookCredential{Scope: "worker-scope"}, nil
}

func (k *cwdRecordingPlaybookKeys) MintBoardSidecarChildWithCwd(root, parentKey, cwd string) (string, PlaybookCredential, error) {
	k.sidecarCwd = cwd
	return "cwd-sidecar-key", PlaybookCredential{Scope: "sidecar-scope"}, nil
}

func (k *cwdRecordingPlaybookKeys) EnsurePlaybookChildWithCwd(root, key string, credential PlaybookCredential, cwd string) error {
	return nil
}

// cwdRecordingLeadKeys records the cwd a lead mint/ensure was asked to
// record, delegating to the plain fake lead keys.
type cwdRecordingLeadKeys struct {
	*fakeLeadKeys
	mu            sync.Mutex
	mintCwds      []string
	ensureLeadCwd []string
}

func (k *cwdRecordingLeadKeys) MintLeadWithCwd(root, cwd string) (string, error) {
	k.mu.Lock()
	k.mintCwds = append(k.mintCwds, cwd)
	k.mu.Unlock()
	return k.fakeLeadKeys.MintLead(root)
}

func (k *cwdRecordingLeadKeys) EnsureLeadWithCwd(canonical, key, cwd string) error {
	k.mu.Lock()
	k.ensureLeadCwd = append(k.ensureLeadCwd, cwd)
	k.mu.Unlock()
	return k.fakeLeadKeys.EnsureLead(canonical, key)
}

// TestRunnerCwdLeadAndMigrationMint proves a hosted lead launch records no
// synthesized cwd (a lead runs at its canonical root), and a migration
// destination mint — the preallocated-key path — records none either.
func TestRunnerCwdLeadAndMigrationMint(t *testing.T) {
	h := newLeadHarness(t)
	rec := &cwdRecordingLeadKeys{fakeLeadKeys: &fakeLeadKeys{}}
	h.opts.LeadKeys = rec
	h.keys = rec.fakeLeadKeys
	h.start()

	h.lead(BackendClaude, LeadOptions{})
	rec.mu.Lock()
	mints := append([]string{}, rec.mintCwds...)
	rec.mu.Unlock()
	if len(mints) != 1 || mints[0] != "" {
		t.Fatalf("lead mint cwds = %v, want exactly one empty (no synthesized cwd)", mints)
	}

	key, id, err := h.runner.mintMigrationDestination(h.root, false)
	if err != nil || key == "" || id == "" {
		t.Fatalf("mintMigrationDestination = %q, %q, %v", key, id, err)
	}
	rec.mu.Lock()
	mints = append([]string{}, rec.mintCwds...)
	rec.mu.Unlock()
	if len(mints) != 2 || mints[1] != "" {
		t.Fatalf("migration destination mint cwds = %v, want second empty", mints)
	}
}
