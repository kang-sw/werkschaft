package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// TestAgyCompanionLegacyDerivationOrdinaryOnly pins the role-aware ceiling:
// ordinary AGY leads derive workdir-write for every unmapped mode, hidden
// companion roles (work/body/Studio/mini) keep the prior unresolved
// derivation, and explicit LegacyModes mappings still apply to every role.
func TestAgyCompanionLegacyDerivationOrdinaryOnly(t *testing.T) {
	t.Parallel()
	p := BuiltinBackendRegistrations()[BackendAgy].Permission
	if !p.LegacyDefaultOrdinaryOnly || p.LegacyDefault != PermissionWorkdirWrite {
		t.Fatalf("agy policy = %+v, want ordinary-only workdir-write default", p)
	}
	modes := []string{"", "plan", "bypass", "default"}
	for _, mode := range modes {
		if got := p.legacyLevel(mode); got != PermissionWorkdirWrite {
			t.Fatalf("ordinary legacyLevel(%q) = %q, want workdir-write", mode, got)
		}
		if got := p.legacyLevelForRole(mode, ""); got != PermissionWorkdirWrite {
			t.Fatalf("ordinary legacyLevelForRole(%q, \"\") = %q, want workdir-write", mode, got)
		}
		for _, role := range []string{companionRoleWork, companionRoleBody, companionRoleRigStudio, CompanionRoleMiniAssistant} {
			if got := p.legacyLevelForRole(mode, role); got != "" {
				t.Fatalf("hidden legacyLevelForRole(%q, %q) = %q, want unresolved", mode, role, got)
			}
		}
	}
	// Explicit mappings are intact for hidden roles, and a backend without
	// the opt-in keeps deriving LegacyDefault for them (Claude maps ""
	// explicitly to workdir-write).
	q := PermissionPolicy{LegacyModes: map[string]PermissionLevel{"plan": PermissionReadOnly}, LegacyDefault: PermissionWorkdirWrite, LegacyDefaultOrdinaryOnly: true}
	if got := q.legacyLevelForRole("plan", companionRoleWork); got != PermissionReadOnly {
		t.Fatalf("explicit mapping hidden = %q, want read-only", got)
	}
	if got := q.legacyLevelForRole("", companionRoleWork); got != "" {
		t.Fatalf("ordinary-only default hidden = %q, want unresolved", got)
	}
	if got := q.legacyLevelForRole("", ""); got != PermissionWorkdirWrite {
		t.Fatalf("ordinary-only default ordinary = %q, want workdir-write", got)
	}
	claude := BuiltinBackendRegistrations()[BackendClaude].Permission
	if claude.LegacyDefaultOrdinaryOnly {
		t.Fatal("claude must not opt into ordinary-only derivation")
	}
	if got := claude.legacyLevelForRole("", companionRoleWork); got != PermissionWorkdirWrite {
		t.Fatalf("claude explicit \"\" mapping hidden = %q, want workdir-write", got)
	}
}

// TestAgyCompanionExternalMCPFileWriteAuthority drives the real external
// lead MCP binding (bindExternalLeadMCP -> PerCallAuthority ->
// resolveLeadPermission): ordinary AGY modes bind workdir-write, hidden
// work/body stay unresolved, and Studio keeps its nil binding (pack
// confinement lives in the approval policy, shell stays refused).
func TestAgyCompanionExternalMCPFileWriteAuthority(t *testing.T) {
	t.Parallel()
	bind := func(t *testing.T, mode, role string) *wsfs.FileWriteSession {
		t.Helper()
		root := t.TempDir()
		r := NewRunner(Options{Dir: t.TempDir(), Backends: BuiltinBackendRegistrations()})
		r.SetEndpoint("http://127.0.0.1:1")
		rec := Record{ReplyID: "lead", Backend: BackendAgy, Root: root, Lead: true, PermissionMode: mode, CompanionRole: role}
		c := &conv{r: r, rec: rec, dir: t.TempDir()}
		session := r.attachMCP(rec.ReplyID, "", nil, root, 0, rec.Backend)
		if session == nil {
			t.Fatal("attachMCP returned nil")
		}
		c.bindExternalLeadMCP(session, rec)
		session.Started(nil, 1)
		hello, _, ok := r.ResolveMCPToken(session.Token)
		if !ok {
			t.Fatal("lead token did not resolve")
		}
		return hello.FileWrites
	}
	for _, mode := range []string{"", "plan", "bypass", "default"} {
		files := bind(t, mode, "")
		if files == nil || files.AuthorityForCall() != wsfs.AuthorityWorkdirWrite {
			t.Fatalf("ordinary AGY mode %q authority = %+v, want workdir-write", mode, files)
		}
	}
	for _, role := range []string{companionRoleWork, companionRoleBody} {
		for _, mode := range []string{"", "default"} {
			files := bind(t, mode, role)
			if files == nil {
				t.Fatalf("hidden %s mode %q lost its file binding, want unresolved binding", role, mode)
			}
			if got := files.AuthorityForCall(); got != "" {
				t.Fatalf("hidden %s mode %q authority = %q, want unresolved", role, mode, got)
			}
		}
	}
	if files := bind(t, "default", companionRoleRigStudio); files != nil {
		t.Fatalf("Studio gained a file binding: %+v, want nil pack-confined fallback", files)
	}
	// Shell denials and Studio pack confinement survive the ceiling change.
	root := t.TempDir()
	for _, role := range []string{companionRoleWork, companionRoleBody, companionRoleRigStudio} {
		rec := Record{Backend: BackendAgy, CompanionRole: role, Root: root}
		if companionApprovalAllows(rec, ApprovalRequest{Tool: "Bash"}) {
			t.Fatalf("%s shell request allowed", role)
		}
		if companionApprovalAllows(rec, ApprovalRequest{Tool: agyCommandTool, Kind: "execute"}) {
			t.Fatalf("%s agy command request allowed", role)
		}
	}
	studio := Record{Backend: BackendAgy, CompanionRole: companionRoleRigStudio, Root: root}
	if !companionApprovalAllows(studio, ApprovalRequest{Tool: "write_to_file", Input: json.RawMessage(`{"TargetFile":"clips-v2/new.clip2.json"}`)}) {
		t.Fatal("Studio pack write refused")
	}
	outside := `{"TargetFile":` + quoteStudio(t.TempDir()+"/x.json") + `}`
	if companionApprovalAllows(studio, ApprovalRequest{Tool: "write_to_file", Input: json.RawMessage(outside)}) {
		t.Fatal("Studio outside-pack write allowed")
	}
}

// TestAgyCompanionLaunchSpecAndProjectedAuthority proves the companion
// launch StartSpec field assigned after the companion mode override stays
// unresolved for a hidden AGY role, and that projectedAuthority does not
// fall back to the ordinary derivation for hidden roles.
func TestAgyCompanionLaunchSpecAndProjectedAuthority(t *testing.T) {
	t.Parallel()
	env := newSwitchTestEnv(t, nil)
	st := env.createLead(BackendAgy, LeadOptions{CompanionRole: companionRoleWork, PermissionMode: "bypass"})
	if rec := env.diskRecord(st.ID); rec.PermissionMode != "default" || rec.AgyBypass {
		t.Fatalf("companion create widened mode: %+v", rec)
	}
	env.sendAndSettle(st.ID, "work", env.agy, "agy-companion-1")
	starts, _, _ := env.agy.snapshot()
	if len(starts) == 0 {
		t.Fatal("no AGY companion launch captured")
	}
	spec := starts[len(starts)-1]
	if spec.PermissionLevel != "" {
		t.Fatalf("companion launch spec level = %q, want unresolved", spec.PermissionLevel)
	}
	if spec.Lead == nil || spec.Lead.PermissionMode != "default" {
		t.Fatalf("companion launch spec = %+v, want mode default", spec.Lead)
	}
	state, err := env.runner.Get(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.PermissionLevel != "" {
		t.Fatalf("hidden AGY state level = %q, want unresolved", state.PermissionLevel)
	}
	r := env.runner
	ordinary := Record{ReplyID: "agy-companion-ordinary", Backend: BackendAgy, Lead: true, PermissionMode: "default"}
	if got := r.projectedAuthority(ordinary, ""); got != string(PermissionWorkdirWrite) {
		t.Fatalf("ordinary projected authority = %q, want workdir-write", got)
	}
	for _, role := range []string{companionRoleWork, companionRoleBody} {
		hidden := Record{ReplyID: "agy-companion-hidden-" + role, Backend: BackendAgy, Lead: true, PermissionMode: "default", CompanionRole: role}
		if got := r.projectedAuthority(hidden, ""); got != "" {
			t.Fatalf("hidden %s projected authority = %q, want unresolved", role, got)
		}
	}
}

// TestAgyCompanionSwitchTargetPreservesRole proves the harness-switch
// preflight synthetic target keeps the current companion role: a hidden
// Claude lead at workdir-write (explicit mapping) switching to AGY must
// not borrow the ordinary AGY workdir-write derivation, so the non-user
// companion seam refuses the unresolved target with 403.
func TestAgyCompanionSwitchTargetPreservesRole(t *testing.T) {
	t.Parallel()
	env := newSwitchTestEnv(t, nil)
	st := env.createLead(BackendClaude, LeadOptions{CompanionRole: companionRoleWork, PermissionMode: "default"})
	wsKey := env.diskRecord(st.ID).WSKey
	err := env.runner.SwitchCompanionHarness(context.Background(), wsKey, HarnessSwitchSpec{Backend: BackendAgy})
	var re *requestError
	if !errors.As(err, &re) || re.status != http.StatusForbidden {
		t.Fatalf("hidden switch to agy err = %v, want 403", err)
	}
	if rec := env.diskRecord(st.ID); rec.Backend != BackendClaude {
		t.Fatalf("refused switch changed backend: %+v", rec)
	}
}
