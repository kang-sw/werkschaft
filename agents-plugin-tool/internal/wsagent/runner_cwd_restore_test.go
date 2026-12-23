package wsagent

import (
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// cwdRestoreLeadKeys records the cwd each WithCwd lead ensure was asked to
// record, delegating to the plain fake companion lead keys.
type cwdRestoreLeadKeys struct {
	*fakeCompanionLeadKeys
	mu                  sync.Mutex
	ensureCwds          []string
	companionEnsureCwds []string
}

func (k *cwdRestoreLeadKeys) MintLeadWithCwd(root, cwd string) (string, error) {
	return k.MintLead(root)
}

func (k *cwdRestoreLeadKeys) EnsureLeadWithCwd(canonical, key, cwd string) error {
	k.mu.Lock()
	k.ensureCwds = append(k.ensureCwds, cwd)
	k.mu.Unlock()
	return k.EnsureLead(canonical, key)
}

func (k *cwdRestoreLeadKeys) MintCompanionLeadWithCwd(root, role, cwd string) (string, error) {
	return k.MintCompanionLead(root, role)
}

func (k *cwdRestoreLeadKeys) EnsureCompanionLeadWithCwd(canonical, key, role, cwd string) error {
	k.mu.Lock()
	k.companionEnsureCwds = append(k.companionEnsureCwds, cwd)
	k.mu.Unlock()
	return k.EnsureCompanionLead(canonical, key, role)
}

func (k *cwdRestoreLeadKeys) recorded() (ensure, companion []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string{}, k.ensureCwds...), append([]string{}, k.companionEnsureCwds...)
}

// cwdRestoreKeys records the cwd each WithCwd worker/playbook ensure was
// asked to record, delegating to the plain fake keys.
type cwdRestoreKeys struct {
	*fakeKeys
	mu                 sync.Mutex
	ensureCwds         []string
	playbookEnsureCwds []string
}

func (k *cwdRestoreKeys) MintWithCwd(root, cwd string) (string, error) {
	return k.Mint(root)
}

func (k *cwdRestoreKeys) EnsureWithCwd(root, key, cwd string) error {
	k.mu.Lock()
	k.ensureCwds = append(k.ensureCwds, cwd)
	k.mu.Unlock()
	return k.Ensure(root, key)
}

func (k *cwdRestoreKeys) MintPlaybookChild(root, parentKey, role string) (string, PlaybookCredential, error) {
	return "plain-playbook-key", PlaybookCredential{Scope: "delegate"}, nil
}

func (k *cwdRestoreKeys) MintPlaybookChildWithCwd(root, parentKey, role, cwd string) (string, PlaybookCredential, error) {
	return k.MintPlaybookChild(root, parentKey, role)
}

func (k *cwdRestoreKeys) MintBoardSidecarChild(root, parentKey string) (string, PlaybookCredential, error) {
	return "plain-sidecar-key", PlaybookCredential{Scope: "lead"}, nil
}

func (k *cwdRestoreKeys) MintBoardSidecarChildWithCwd(root, parentKey, cwd string) (string, PlaybookCredential, error) {
	return k.MintBoardSidecarChild(root, parentKey)
}

func (k *cwdRestoreKeys) EnsurePlaybookChild(root, key string, credential PlaybookCredential) error {
	return nil
}

func (k *cwdRestoreKeys) EnsurePlaybookChildWithCwd(root, key string, credential PlaybookCredential, cwd string) error {
	k.mu.Lock()
	k.playbookEnsureCwds = append(k.playbookEnsureCwds, cwd)
	k.mu.Unlock()
	return nil
}

func (k *cwdRestoreKeys) recorded() (ensure, playbook []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string{}, k.ensureCwds...), append([]string{}, k.playbookEnsureCwds...)
}

// plainPlaybookKeys implements PlaybookChildKeyStore without any WithCwd
// form, for the fallback path.
type plainPlaybookKeys struct {
	ensured []string
}

func (k *plainPlaybookKeys) Mint(string) (string, error) { return "plain-key", nil }
func (k *plainPlaybookKeys) Ensure(_, key string) error {
	k.ensured = append(k.ensured, key)
	return nil
}
func (k *plainPlaybookKeys) MintPlaybookChild(root, parentKey, role string) (string, PlaybookCredential, error) {
	return "plain-playbook-key", PlaybookCredential{Scope: "delegate"}, nil
}
func (k *plainPlaybookKeys) EnsurePlaybookChild(root, key string, credential PlaybookCredential) error {
	k.ensured = append(k.ensured, key)
	return nil
}

// TestRunnerCwdRestoreLeadKey proves conv.ensureLeadKey (the process-start
// restore) records the record's distinct cwd through the WithCwd forms —
// companion included — and synthesizes nothing for same-root records.
func TestRunnerCwdRestoreLeadKey(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "root")
	sub := filepath.Join(root, "sub")

	rec := &cwdRestoreLeadKeys{fakeCompanionLeadKeys: &fakeCompanionLeadKeys{}}
	r := &Runner{}
	r.opts.LeadKeys = rec
	c := &conv{r: r}

	if err := c.ensureLeadKey(Record{Root: root, WSKey: "lead-key", Cwd: sub}); err != nil {
		t.Fatal(err)
	}
	if err := c.ensureLeadKey(Record{Root: root, WSKey: "lead-key"}); err != nil {
		t.Fatal(err)
	}
	if err := c.ensureLeadKey(Record{Root: root, WSKey: "lead-key", Cwd: root}); err != nil {
		t.Fatal(err)
	}
	if err := c.ensureLeadKey(Record{Root: root, WSKey: "companion-key", Cwd: sub, CompanionRole: "companion-body"}); err != nil {
		t.Fatal(err)
	}
	ensure, companion := rec.recorded()
	if want := []string{filepath.Clean(sub), "", ""}; !slices.Equal(ensure, want) {
		t.Fatalf("lead ensure cwds = %v, want %v", ensure, want)
	}
	if want := []string{filepath.Clean(sub)}; !slices.Equal(companion, want) {
		t.Fatalf("companion ensure cwds = %v, want %v", companion, want)
	}

	// A companion record against a store without the companion extension
	// falls through to the plain lead ensure, as before.
	plain := &fakeLeadKeys{}
	r.opts.LeadKeys = plain
	if err := c.ensureLeadKey(Record{Root: root, WSKey: "lead-key", Cwd: sub, CompanionRole: "companion-body"}); err != nil {
		t.Fatal(err)
	}
	plain.mu.Lock()
	ensured := append([]string{}, plain.ensured...)
	plain.mu.Unlock()
	if !slices.Equal(ensured, []string{"lead-key"}) {
		t.Fatalf("plain-store ensured = %v, want [lead-key]", ensured)
	}
}

// TestRunnerCwdRestoreWorkerKey proves ensureWorkerKey records the
// record's distinct cwd for plain and playbook-credential workers, and
// falls back to the plain ensure for stores without WithCwd forms.
func TestRunnerCwdRestoreWorkerKey(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "root")
	sub := filepath.Join(root, "sub")
	external := t.TempDir()

	rec := &cwdRestoreKeys{fakeKeys: &fakeKeys{}}
	r := &Runner{}
	r.opts.Keys = rec

	if err := r.ensureWorkerKey(Record{Root: root, WSKey: "worker-key", Cwd: sub}); err != nil {
		t.Fatal(err)
	}
	if err := r.ensureWorkerKey(Record{Root: root, WSKey: "worker-key"}); err != nil {
		t.Fatal(err)
	}
	credential := &PlaybookCredential{Scope: "delegate", SpawnerKey: "parent-key"}
	if err := r.ensureWorkerKey(Record{Root: root, WSKey: "playbook-key", Cwd: external, PlaybookCredential: credential}); err != nil {
		t.Fatal(err)
	}
	ensure, playbook := rec.recorded()
	if want := []string{filepath.Clean(sub), ""}; !slices.Equal(ensure, want) {
		t.Fatalf("worker ensure cwds = %v, want %v", ensure, want)
	}
	if want := []string{filepath.Clean(external)}; !slices.Equal(playbook, want) {
		t.Fatalf("playbook ensure cwds = %v, want %v", playbook, want)
	}

	// Fallbacks: plain fake stores ensure exactly as before.
	plainKeys := &fakeKeys{}
	r.opts.Keys = plainKeys
	if err := r.ensureWorkerKey(Record{Root: root, WSKey: "worker-key", Cwd: sub}); err != nil {
		t.Fatal(err)
	}
	plainKeys.mu.Lock()
	ensured := append([]string{}, plainKeys.ensured...)
	plainKeys.mu.Unlock()
	if !slices.Equal(ensured, []string{"worker-key"}) {
		t.Fatalf("fallback worker ensured = %v, want [worker-key]", ensured)
	}

	plainPlaybook := &plainPlaybookKeys{}
	r.opts.Keys = plainPlaybook
	if err := r.ensureWorkerKey(Record{Root: root, WSKey: "playbook-key", Cwd: sub, PlaybookCredential: credential}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plainPlaybook.ensured, []string{"playbook-key"}) {
		t.Fatalf("fallback playbook ensured = %v, want [playbook-key]", plainPlaybook.ensured)
	}
}

// TestRunnerCwdRestoreTakeoverEnsure pins the handoff wiring composition:
// the takeover LeadSession's recorded cwd (distinct from its root) is what
// the ensure records, and a same-root session records nothing. The full
// takeover flow is covered by the existing Takeover tests.
func TestRunnerCwdRestoreTakeoverEnsure(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "root")
	sub := filepath.Join(root, "sub")

	ls := LeadSession{Key: "lead-key", Root: root, Cwd: sub}
	rec := &cwdRestoreLeadKeys{fakeCompanionLeadKeys: &fakeCompanionLeadKeys{}}
	if err := ensureLeadWithLaunchCwd(rec, ls.Root, ls.Key, distinctLaunchCwd(ls.Root, ls.Cwd)); err != nil {
		t.Fatal(err)
	}
	ls.Cwd = root
	if err := ensureLeadWithLaunchCwd(rec, ls.Root, ls.Key, distinctLaunchCwd(ls.Root, ls.Cwd)); err != nil {
		t.Fatal(err)
	}
	ensure, _ := rec.recorded()
	if want := []string{filepath.Clean(sub), ""}; !slices.Equal(ensure, want) {
		t.Fatalf("takeover ensure cwds = %v, want %v", ensure, want)
	}
}
