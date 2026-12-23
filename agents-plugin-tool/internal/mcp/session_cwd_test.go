package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSessionCwdMintVariants proves every AgentKeyStore mint variant can
// record the launch working directory, that plain mints record none
// (unknown, fail-open), and that scope/parent/companion identity is
// unchanged by recording a cwd.
func TestSessionCwdMintVariants(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	keys := NewAgentKeyStore()

	check := func(name, key, wantCwd string) {
		t.Helper()
		entry, ok := keys.store.lookup(key)
		if !ok {
			t.Fatalf("%s: key %q has no record", name, key)
		}
		if entry.cwd != wantCwd {
			t.Fatalf("%s: lookup cwd = %q, want %q (entry %+v)", name, entry.cwd, wantCwd, entry)
		}
		d, err := keys.store.dirs()
		if err != nil {
			t.Fatal(err)
		}
		record, ok := keys.store.readRecord(d, key, partKey)
		if !ok || record.HarnessCwd != wantCwd {
			t.Fatalf("%s: stored HarnessCwd = %q (%v), want %q", name, record.HarnessCwd, ok, wantCwd)
		}
	}

	plain, err := keys.Mint(root)
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	check("Mint", plain, "")

	minted, err := keys.MintWithCwd(root, sub)
	if err != nil {
		t.Fatalf("MintWithCwd: %v", err)
	}
	check("MintWithCwd", minted, filepath.Clean(sub))

	trailing, err := keys.MintWithCwd(root, sub+string(filepath.Separator))
	if err != nil {
		t.Fatalf("MintWithCwd trailing: %v", err)
	}
	check("MintWithCwd trailing separator", trailing, filepath.Clean(sub))

	relative, err := keys.MintWithCwd(root, filepath.Join("rel", "sub"))
	if err != nil {
		t.Fatalf("MintWithCwd relative: %v", err)
	}
	check("MintWithCwd relative records nothing", relative, "")

	parent, err := keys.store.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	child, err := keys.MintChildWithCwd(root, parent, external)
	if err != nil {
		t.Fatalf("MintChildWithCwd: %v", err)
	}
	check("MintChildWithCwd", child, filepath.Clean(external))
	if entry, _ := keys.store.lookup(child); entry.scope != roleDelegate || entry.parent != "" {
		t.Fatalf("MintChildWithCwd identity = %+v, want parentless delegate", entry)
	}
	if policy, ok := func() (string, bool) {
		d, err := keys.store.dirs()
		if err != nil {
			t.Fatal(err)
		}
		return keys.store.policyParentOf(d, child)
	}(); !ok || policy != parent {
		t.Fatalf("MintChildWithCwd policy parent = %q (%v), want %q", policy, ok, parent)
	}

	playbook, credential, err := keys.MintPlaybookChildWithCwd(root, parent, "worker", sub)
	if err != nil {
		t.Fatalf("MintPlaybookChildWithCwd: %v", err)
	}
	if !credential.Parented || credential.Scope != string(roleLead) {
		t.Fatalf("playbook credential = %+v, want parented lead", credential)
	}
	check("MintPlaybookChildWithCwd", playbook, filepath.Clean(sub))

	sidecar, sidecarCredential, err := keys.MintBoardSidecarChildWithCwd(root, parent, sub)
	if err != nil {
		t.Fatalf("MintBoardSidecarChildWithCwd: %v", err)
	}
	if !sidecarCredential.Parented || sidecarCredential.Scope != string(roleLead) {
		t.Fatalf("sidecar credential = %+v, want parented lead", sidecarCredential)
	}
	check("MintBoardSidecarChildWithCwd", sidecar, filepath.Clean(sub))

	lead, err := keys.MintLeadWithCwd(root, sub)
	if err != nil {
		t.Fatalf("MintLeadWithCwd: %v", err)
	}
	check("MintLeadWithCwd", lead, filepath.Clean(sub))
	if entry, _ := keys.store.lookup(lead); entry.scope != roleLead || entry.parent != "" {
		t.Fatalf("MintLeadWithCwd identity = %+v, want parentless lead", entry)
	}
	if want, err := keys.LeadRoot(root); err != nil || func() string { e, _ := keys.store.lookup(lead); return e.root }() != want {
		t.Fatalf("MintLeadWithCwd root does not match LeadRoot %q (%v)", want, err)
	}

	companion, err := keys.MintCompanionLeadWithCwd(root, CompanionRoleBody, sub)
	if err != nil {
		t.Fatalf("MintCompanionLeadWithCwd: %v", err)
	}
	check("MintCompanionLeadWithCwd", companion, filepath.Clean(sub))
	if entry, _ := keys.store.lookup(companion); entry.companionRole != CompanionRoleBody || entry.scope != roleLead {
		t.Fatalf("MintCompanionLeadWithCwd identity = %+v, want companion lead", entry)
	}
}

// TestSessionCwdProjections proves the recorded cwd reaches every
// sessionEntry/sessionContext projection: lookup, inspect,
// inspectAndTouch, the intake cache, resolveSession in its identity,
// intake, active, lookup, and mint modes, and entry()/contextForEntry
// round-trips.
func TestSessionCwdProjections(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	canonical := canonicalRootForTest(t, root)
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	want := filepath.Clean(sub)

	key, err := s.sessions.mintCwd(canonical, roleDelegate, "", sub)
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := s.sessions.lookup(key); !ok || entry.cwd != want {
		t.Fatalf("lookup cwd = %q (%v), want %q", entry.cwd, ok, want)
	}
	if entry, found, transient := s.sessions.inspect(key); !found || transient || entry.cwd != want {
		t.Fatalf("inspect cwd = %q (%v,%v), want %q", entry.cwd, found, transient, want)
	}
	if entry, found, transient := s.sessions.inspectAndTouch(key); !found || transient || entry.cwd != want {
		t.Fatalf("inspectAndTouch cwd = %q (%v,%v), want %q", entry.cwd, found, transient, want)
	}
	if entry, ok := s.intakeSession(key); !ok || entry.cwd != want {
		t.Fatalf("intakeSession cwd = %q (%v), want %q", entry.cwd, ok, want)
	}
	if entry, ok := s.lookupSession(key); !ok || entry.cwd != want {
		t.Fatalf("lookupSession cwd = %q (%v), want %q", entry.cwd, ok, want)
	}
	for _, mode := range []sessionAccessMode{sessionAccessIdentity, sessionAccessIntake, sessionAccessActive, sessionAccessLookup} {
		got, err := s.resolveSession(sessionAccess{mode: mode, key: key})
		if err != nil || !got.found || got.cwd != want || got.entry().cwd != want {
			t.Fatalf("%s context cwd = %q entry %q (%+v, %v), want %q", mode, got.cwd, got.entry().cwd, got, err, want)
		}
	}
	if got := contextForEntry(key, sessionEntry{root: canonical, cwd: want}, true); got.cwd != want || got.entry().cwd != want {
		t.Fatalf("contextForEntry round-trip = %+v, want cwd %q", got, want)
	}

	// Mint modes record the cwd on the new key and project it back.
	for _, mode := range []sessionAccessMode{sessionAccessMintIdentity, sessionAccessMint, sessionAccessBootstrap} {
		got, err := s.resolveSession(sessionAccess{mode: mode, root: canonical, scope: roleDelegate, cwd: sub})
		if err != nil || !got.found || got.cwd != want {
			t.Fatalf("%s mint cwd = %q (%+v, %v), want %q", mode, got.cwd, got, err, want)
		}
		if record := keyRecordForTest(t, s, got.key); record.HarnessCwd != want {
			t.Fatalf("%s mint stored HarnessCwd = %q, want %q", mode, record.HarnessCwd, want)
		}
	}

	// Unknown cwd stays empty (fail-open) through the same projections.
	plain, err := s.sessions.mint(canonical, roleDelegate, "")
	if err != nil {
		t.Fatal(err)
	}
	if entry, ok := s.sessions.lookup(plain); !ok || entry.cwd != "" {
		t.Fatalf("plain lookup cwd = %q (%v), want empty", entry.cwd, ok)
	}
	if got, err := s.resolveSession(sessionAccess{mode: sessionAccessIdentity, key: plain}); err != nil || got.cwd != "" {
		t.Fatalf("plain identity cwd = %q (%v), want empty", got.cwd, err)
	}
}

// TestSessionCwdLoginPreserved proves the ferrule login recording keeps\n// its semantics: a login reporting a harness cwd replaces the mint-time\n// value, and a login reporting none leaves it intact.
func TestSessionCwdLoginPreserved(t *testing.T) {
	root, s := hostedLoginEnv(t)
	t.Setenv(envHostedSession, "")
	canonical := canonicalRootForTest(t, root)
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()

	key, err := s.sessions.mintCwd(canonical, roleLead, "", sub)
	if err != nil {
		t.Fatal(err)
	}
	s.recordHarnessSession(key, map[string]any{})
	if record := keyRecordForTest(t, s, key); record.HarnessCwd != filepath.Clean(sub) {
		t.Fatalf("empty login changed HarnessCwd = %q, want mint-time %q", record.HarnessCwd, sub)
	}
	s.recordHarnessSession(key, map[string]any{"harness_session": "harness-session-1", "harness_cwd": external})
	if record := keyRecordForTest(t, s, key); record.HarnessCwd != filepath.Clean(external) || record.HarnessSession != "harness-session-1" {
		t.Fatalf("login record = %+v, want harness cwd %q", record, external)
	}
	if entry, ok := s.sessions.lookup(key); !ok || entry.cwd != filepath.Clean(external) {
		t.Fatalf("post-login lookup cwd = %q (%v)", entry.cwd, ok)
	}
}

// TestSessionCwdEnsureRestore proves a pruned key re-created through an
// Ensure*WithCwd variant records the launch cwd again, an existing record
// without one is backfilled, and a recorded cwd is never overwritten.
func TestSessionCwdEnsureRestore(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	keys := NewAgentKeyStore()
	wantSub := filepath.Clean(sub)

	cwdOf := func(key string) string {
		t.Helper()
		entry, ok := keys.store.lookup(key)
		if !ok {
			t.Fatalf("key %q has no record", key)
		}
		return entry.cwd
	}

	// Pruned + recreated delegate.
	delegate, err := keys.MintWithCwd(root, sub)
	if err != nil {
		t.Fatal(err)
	}
	sessionTestDelete(t, keys.store, delegate)
	if err := keys.EnsureWithCwd(root, delegate, sub); err != nil {
		t.Fatalf("EnsureWithCwd after delete: %v", err)
	}
	if got := cwdOf(delegate); got != wantSub {
		t.Fatalf("recreated delegate cwd = %q, want %q", got, wantSub)
	}

	// Backfill only: an existing empty cwd is filled, a recorded one kept.
	plain, err := keys.Mint(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.EnsureWithCwd(root, plain, sub); err != nil {
		t.Fatalf("EnsureWithCwd backfill: %v", err)
	}
	if got := cwdOf(plain); got != wantSub {
		t.Fatalf("backfilled cwd = %q, want %q", got, wantSub)
	}
	if err := keys.EnsureWithCwd(root, plain, external); err != nil {
		t.Fatalf("EnsureWithCwd overwrite attempt: %v", err)
	}
	if got := cwdOf(plain); got != wantSub {
		t.Fatalf("recorded cwd overwritten to %q, want %q", got, wantSub)
	}
	// Plain Ensure never touches a recorded cwd.
	if err := keys.Ensure(root, plain); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got := cwdOf(plain); got != wantSub {
		t.Fatalf("plain Ensure changed cwd to %q", got)
	}

	// Lead restore.
	lead, err := keys.MintLeadWithCwd(root, sub)
	if err != nil {
		t.Fatal(err)
	}
	leadRoot, err := keys.LeadRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	sessionTestDelete(t, keys.store, lead)
	if err := keys.EnsureLeadWithCwd(leadRoot, lead, sub); err != nil {
		t.Fatalf("EnsureLeadWithCwd after delete: %v", err)
	}
	if got := cwdOf(lead); got != wantSub {
		t.Fatalf("recreated lead cwd = %q, want %q", got, wantSub)
	}

	// Playbook child restore keeps scope/lineage and records cwd.
	parent, err := keys.store.mint(root, roleLead, "")
	if err != nil {
		t.Fatal(err)
	}
	playbook, credential, err := keys.MintPlaybookChildWithCwd(root, parent, "worker", sub)
	if err != nil {
		t.Fatal(err)
	}
	sessionTestDelete(t, keys.store, playbook)
	if err := keys.EnsurePlaybookChildWithCwd(root, playbook, credential, sub); err != nil {
		t.Fatalf("EnsurePlaybookChildWithCwd after delete: %v", err)
	}
	if got := cwdOf(playbook); got != wantSub {
		t.Fatalf("recreated playbook cwd = %q, want %q", got, wantSub)
	}
	if entry, _ := keys.store.lookup(playbook); entry.scope != roleLead || entry.parent != parent {
		t.Fatalf("recreated playbook identity = %+v, want parented lead", entry)
	}

	// Companion lead restore.
	companion, err := keys.MintCompanionLeadWithCwd(root, CompanionRoleBody, sub)
	if err != nil {
		t.Fatal(err)
	}
	companionRoot := func() string {
		entry, _ := keys.store.lookup(companion)
		return entry.root
	}()
	sessionTestDelete(t, keys.store, companion)
	if err := keys.EnsureCompanionLeadWithCwd(companionRoot, companion, CompanionRoleBody, sub); err != nil {
		t.Fatalf("EnsureCompanionLeadWithCwd after delete: %v", err)
	}
	if got := cwdOf(companion); got != wantSub {
		t.Fatalf("recreated companion cwd = %q, want %q", got, wantSub)
	}
}
