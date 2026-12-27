package wsagent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// owner_grant_approval_test.go covers the Owner grant card's lifecycle and
// the gates that refuse before any card is shown.

// TestOwnerGrantDenyAndCancelMutateNothing: Deny (with the user's message)
// and cancellation of the waiting call both fail closed with no grant
// written; a cancelled card is withdrawn and a late answer conflicts.
func TestOwnerGrantDenyAndCancelMutateNothing(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"deny", "cancel"} {
		t.Run(how, func(t *testing.T) {
			f := newOwnerGrantFixture(t, how == "cancel")
			a := ownerOutsideDir(t)
			cancel, result := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)})
			card := ownerGrantCards(t, f.h, f.lead, 1)[0]
			if how == "deny" {
				if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, false, "not that folder"); err != nil {
					t.Fatal(err)
				}
				agentRefused(t, ownerGrantResult(t, result).err, 403, "denied", "not that folder")
			} else {
				cancel()
				if err := ownerGrantResult(t, result).err; !errors.Is(err, context.Canceled) {
					t.Fatalf("cancelled call = %v", err)
				}
			}
			if n := len(f.h.state(f.lead).Approvals); n != 0 {
				t.Fatalf("%d cards remain", n)
			}
			if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, true, ""); !isConflict(err) {
				t.Fatalf("late answer = %v; want 409", err)
			}
			if len(f.h.record(f.lead).Answered) != 0 {
				t.Fatal("the daemon-owned card was recorded as a process answer")
			}
			f.untouched(how, f.lead, f.child)
		})
	}
}

// TestOwnerGrantPausesTheCallerTimerWhileTheCardWaits: the caller-owned
// timer carried on the context pauses once the card is up and resumes when
// the answer returns, never earlier.
func TestOwnerGrantPausesTheCallerTimerWhileTheCardWaits(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	paused, resumed := make(chan struct{}), make(chan struct{})
	var pauseOnce, resumeOnce sync.Once
	var mu sync.Mutex
	pauses, resumes := 0, 0
	ctx := WithGrantApprovalTimer(context.Background(), func() {
		mu.Lock()
		pauses++
		mu.Unlock()
		pauseOnce.Do(func() { close(paused) })
	}, func() {
		mu.Lock()
		resumes++
		mu.Unlock()
		resumeOnce.Do(func() { close(resumed) })
	})
	_, result := f.ask(ctx, f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(ownerOutsideDir(t))})
	card := ownerGrantCards(t, f.h, f.lead, 1)[0]
	wstestutil.WaitSignal(t, "the caller timer paused for the card", paused)
	// Resume runs only on the answer's return path, which has not begun.
	select {
	case <-resumed:
		t.Fatal("the timer resumed while the card still waits")
	default:
	}
	if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if out := ownerGrantResult(t, result); out.err != nil {
		t.Fatal(out.err)
	}
	mu.Lock()
	defer mu.Unlock()
	if pauses != 1 || resumes != 1 {
		t.Fatalf("pauses=%d resumes=%d", pauses, resumes)
	}
}

// TestOwnerGrantCardSurvivesDaemonSweeps: clearing approvals, exec mode
// rechecks, cutover rejection and the bypass and companion settlements
// never answer or drop the daemon-owned card; Allow still commits.
func TestOwnerGrantCardSurvivesDaemonSweeps(t *testing.T) {
	t.Parallel()
	h := ownerGrantHarness(t)
	h.opts.Backends["owner-sweep"] = BackendRegistration{WorkerAutoApprove: true, ExecCutover: &ExecCutoverSupport{RejectTools: []string{ownerGrantTool}}}
	f := &ownerGrantFixture{t: t, h: h}
	ownerGrantStart(h, nil)
	f.lead, f.caller = f.newLead(LeadOptions{PermissionLevel: PermissionWorkdirWrite})
	f.child = f.spawn(f.caller, "workdir-write")
	a := ownerOutsideDir(t)
	_, result := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(a)})
	card := ownerGrantCards(t, h, f.lead, 1)[0]
	c := h.runner.conv(f.lead)
	c.do(func() { c.recheckExecApprovals(); c.clearApprovals() })
	if got := ownerGrantCards(t, h, f.lead, 1)[0]; got.ID != card.ID {
		t.Fatal("clear or recheck replaced the card")
	}
	for _, sweep := range []string{"cutover", "bypass", "companion", "companion-failure"} {
		var answered, kept int
		c.do(func() {
			proc, rec, cutover := c.proc, c.rec, c.execCutover
			spy := &approvalSpy{Process: proc}
			c.proc = spy
			c.setStatus(func() { c.rec.Backend = "owner-sweep"; c.execCutover = true })
			switch sweep {
			case "cutover":
				c.rejectCutoverPending()
			case "bypass":
				c.setStatus(func() { c.rec.Lead = false })
				c.execCutover = false
				c.allowAgyBypassPending()
			case "companion", "companion-failure":
				c.setStatus(func() { c.rec.CompanionRole = companionRoleBody })
				if sweep == "companion-failure" {
					c.proc = nil
					c.setStatus(func() { c.approvals = append(c.approvals, ApprovalRequest{ID: "unanswerable", Tool: "native"}) })
				}
				c.settleCompanionPending()
			}
			answered = len(spy.answered)
			kept = 0
			for _, a := range c.approvals {
				if a.ID == card.ID {
					kept++
				}
			}
			c.setStatus(func() {
				c.rec, c.proc, c.execCutover = rec, proc, cutover
				c.approvals = slicesDeleteApproval(c.approvals, "unanswerable")
			})
		})
		if answered != 0 || kept != 1 {
			t.Fatalf("%s: process answers=%d card kept=%d", sweep, answered, kept)
		}
		select {
		case out := <-result:
			t.Fatalf("%s settled the waiting grant: %v", sweep, out.err)
		default:
		}
	}
	if _, err := h.runner.AnswerApproval(f.lead, card.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if out := ownerGrantResult(t, result); out.err != nil {
		t.Fatal(out.err)
	}
	if g := f.grants(f.lead); len(g.Active) != 1 {
		t.Fatalf("lead grants = %+v", g)
	}
}

func slicesDeleteApproval(list []ApprovalRequest, id string) []ApprovalRequest {
	out := list[:0]
	for _, a := range list {
		if a.ID != id {
			out = append(out, a)
		}
	}
	return out
}

// TestOwnerGrantRechecksEligibilityAfterAllow: a lead lowered below
// workdir-write, a child closed, or a lead closed while the card waits
// refuses the call after Allow with nothing written.
func TestOwnerGrantRechecksEligibilityAfterAllow(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"lead-lowered", "child-closed", "lead-closed"} {
		t.Run(change, func(t *testing.T) {
			f := newOwnerGrantFixture(t, false)
			_, result := f.ask(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(ownerOutsideDir(t))})
			card := ownerGrantCards(t, f.h, f.lead, 1)[0]
			switch change {
			case "lead-lowered":
				if _, err := f.h.runner.SetPermissionLevel(f.lead, PermissionReadOnly); err != nil {
					t.Fatal(err)
				}
			case "child-closed":
				if _, err := f.h.runner.CloseConversation(f.child); err != nil {
					t.Fatal(err)
				}
			case "lead-closed":
				if _, err := f.h.runner.CloseConversation(f.lead); err != nil {
					t.Fatal(err)
				}
				if err := ownerGrantResult(t, result).err; err == nil {
					t.Fatal("the closed lead's call succeeded")
				}
				f.untouched(change, f.lead, f.child)
				return
			}
			if _, err := f.h.runner.AnswerApproval(f.lead, card.ID, true, ""); err != nil {
				t.Fatal(err)
			}
			err := ownerGrantResult(t, result).err
			switch change {
			case "lead-lowered":
				agentRefused(t, err, 403, "the lead changed while the directory grant waited")
			case "child-closed":
				// The closed target's loop refuses (409) before the recheck (404).
				if status := requestStatus(err); status != 404 && status != 409 {
					t.Fatalf("closed child = %v (status %d)", err, status)
				}
			}
			f.untouched(change, f.lead, f.child)
		})
	}
}

// TestOwnerGrantIdentityGatesRefuseWithoutACard: only a hosted, top-level,
// explicitly workdir-write lead may ask. A child, an unhosted lead, a
// read-only lead and a companion lead are refused at once with no card; a
// legacy-derived workdir-write lead is told where the user selects explicit
// workdir-write, and no permission row is pinned or created for it.
func TestOwnerGrantIdentityGatesRefuseWithoutACard(t *testing.T) {
	t.Parallel()
	for _, sqlite := range []bool{false, true} {
		t.Run(map[bool]string{false: "legacy", true: "sqlite"}[sqlite], func(t *testing.T) {
			f := newOwnerGrantFixture(t, sqlite)
			outside := writeGrant(ownerOutsideDir(t))
			refused := func(name, lead string, caller AgentCaller, target string, status int, wants ...string) {
				t.Helper()
				_, err := f.h.runner.AgentGrant(context.Background(), caller, AgentGrantRequest{Address: AgentAddress(target), ExtraPaths: outside})
				if err == nil || requestStatus(err) != status {
					t.Fatalf("%s: err = %v, want %d", name, err, status)
				}
				for _, want := range wants {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("%s: err = %q, want %q", name, err, want)
					}
				}
				if lead != "" && len(f.h.state(lead).Approvals) != 0 {
					t.Fatalf("%s showed a card", name)
				}
				f.untouched(name, target)
			}

			grandchild := f.spawn(f.holderOf(f.child), "workdir-write")
			refused("child caller", f.lead, f.holderOf(f.child), grandchild, 403, "write paths must be inside")

			ghost := LeadCaller("noleadrecordhere", f.h.root, BackendClaude, f.h.opts.Config)
			refused("unhosted lead", "", ghost, f.spawn(ghost, "workdir-write"), 403, "write paths must be inside")

			ro, roCaller := f.newLead(LeadOptions{PermissionLevel: PermissionReadOnly})
			refused("read-only lead", ro, roCaller, f.spawn(roCaller, "read-only"), 403, "caller must currently be workdir-write")

			c := f.h.runner.conv(f.lead)
			c.do(func() { c.setStatus(func() { c.rec.CompanionRole = companionRoleBody }) })
			refused("companion lead", f.lead, f.caller, f.child, 403, "write paths must be inside")
			c.do(func() { c.setStatus(func() { c.rec.CompanionRole = "" }) })

			legacy, legacyCaller := f.newLead(LeadOptions{PermissionMode: "acceptEdits"})
			legacyChild := f.spawn(legacyCaller, "workdir-write")
			row := func() bool {
				if f.store != nil {
					snap, err := f.store.Load(context.Background())
					if err != nil {
						t.Fatal(err)
					}
					_, ok := snap.Permissions[legacy]
					return ok
				}
				_, err := os.Stat(filepath.Join(wsdashboard.SessionDir(f.h.dir, legacy), "permission.json"))
				return err == nil
			}
			if row() {
				t.Fatal("fixture: the legacy-derived lead already has a permission row")
			}
			// The hint names the lead menu's exact visible English labels:
			// the level option under the menu's permission row title.
			levelLabel, ok1 := wsi18n.Lookup("en", "js.perm.level.workdir")
			menuLabel, ok2 := wsi18n.Lookup("en", "js.lmenu.perm")
			if !ok1 || !ok2 || levelLabel != "Workdir write" || menuLabel != "Permission" {
				t.Fatalf("lead menu labels = %q (%v) under %q (%v)", levelLabel, ok1, menuLabel, ok2)
			}
			refused("legacy-derived lead", legacy, legacyCaller, legacyChild, 403, "explicitly selected workdir-write",
				fmt.Sprintf("select %q under %q in this lead session's dashboard menu", levelLabel, menuLabel))
			if row() {
				t.Fatal("the refusal pinned a permission row for the legacy-derived lead")
			}
			if _, explicit, _ := f.h.runner.residentPermissionSelection(legacy, wsdashboard.SessionDir(f.h.dir, legacy)); explicit {
				t.Fatal("the refusal made the legacy-derived lead explicit")
			}
			f.untouched("identity gates", f.lead, legacy, ro)
		})
	}
}

// TestOwnerGrantDirectoryGatesRefuseWithoutACard: every requested path
// passes the hard denylist and the Owner directory rules before a card; a
// bad later path refuses the whole call, including its good directories.
func TestOwnerGrantDirectoryGatesRefuseWithoutACard(t *testing.T) {
	t.Parallel()
	f := newOwnerGrantFixture(t, false)
	good := ownerOutsideDir(t)
	gitDir := filepath.Join(ownerOutsideDir(t), ".git")
	gitObjects := filepath.Join(gitDir, "objects")
	if err := os.MkdirAll(gitObjects, 0o755); err != nil {
		t.Fatal(err)
	}
	upperGit := filepath.Join(ownerOutsideDir(t), ".GIT")
	if err := os.Mkdir(upperGit, 0o755); err != nil {
		t.Fatal(err)
	}
	gitLink := filepath.Join(ownerOutsideDir(t), "repo-meta")
	if err := os.Symlink(gitDir, gitLink); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(ownerOutsideDir(t), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cache, err := wsstate.CacheRoot(wsstate.Options{CacheHome: f.h.opts.Config.CacheHome})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	creds, err := wscred.DefaultPath("")
	if err != nil {
		t.Fatal(err)
	}
	// Paths whose refusal names a specific provider denial reason.
	reasons := map[string]string{"credential": "provider credential paths are protected"}
	for name, path := range map[string]string{
		".git":         gitDir,
		"inside .git":  gitObjects,
		".GIT":         upperGit,
		"link to .git": gitLink,
		"file":         file,
		"missing":      filepath.Join(good, "missing"),
		"state dir":    f.h.dir,
		"state parent": filepath.Dir(f.h.dir),
		"cache root":   cache,
		"cache parent": filepath.Dir(cache),
		"credential":   creds,
		"relative":     "relative",
		"tilde":        filepath.Join(good, "~bad"),
	} {
		t.Run(name, func(t *testing.T) {
			for _, paths := range [][]string{{path}, {good, path}} {
				_, err := f.h.runner.AgentGrant(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(paths...)})
				if status := requestStatus(err); status != 400 && status != 403 {
					t.Fatalf("%v: err = %v (status %d)", paths, err, status)
				}
				if reason := reasons[name]; reason != "" {
					agentRefused(t, err, 403, reason)
				}
				if n := len(f.h.state(f.lead).Approvals); n != 0 {
					t.Fatalf("%v showed %d cards", paths, n)
				}
			}
		})
	}
	f.untouched("directory gates", f.lead, f.child)
}

// TestOwnerGrantDirCheckRefusesMalformedUTF8: the Owner-only directory rule
// refuses a raw or canonical spelling that is not valid UTF-8 before any
// filesystem read (the missing path reports UTF-8, not a missing
// directory); the shared canonicalGrantPath denylist has no such rule.
func TestOwnerGrantDirCheckRefusesMalformedUTF8(t *testing.T) {
	t.Parallel()
	good := ownerOutsideDir(t)
	r := newOwnerGrantFixture(t, false).h.runner
	if err := r.ownerGrantDirCheck(good, good); err != nil {
		t.Fatalf("a valid directory = %v", err)
	}
	bad := filepath.Join(good, "bad\xffname")
	for name, pair := range map[string][2]string{"raw": {bad, good}, "canonical": {good, bad}, "both": {bad, bad}} {
		err := r.ownerGrantDirCheck(pair[0], pair[1])
		if err == nil || requestStatus(err) != http.StatusBadRequest || !strings.Contains(err.Error(), "must be valid UTF-8") {
			t.Fatalf("%s malformed spelling = %v (status %d)", name, err, requestStatus(err))
		}
	}
}

// TestOwnerGrantRefusesModelCredentialDirs: native model credential
// locations (CODEX_HOME/auth.json, CLAUDE_CONFIG_DIR/.credentials.json),
// which the shared agent.grant denylist admits, are refused by the Owner
// directory rule with the provider credential reason and no card. The
// fixtures are empty directories under those names: no credential is
// written. t.Setenv keeps this test serial.
func TestOwnerGrantRefusesModelCredentialDirs(t *testing.T) {
	codex, claude := ownerOutsideDir(t), ownerOutsideDir(t)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	f := newOwnerGrantFixture(t, false)
	for name, path := range map[string]string{
		"codex auth":         filepath.Join(codex, "auth.json"),
		"claude credentials": filepath.Join(claude, ".credentials.json"),
	} {
		if err := os.Mkdir(path, 0o755); err != nil {
			t.Fatal(err)
		}
		real, err := f.h.runner.canonicalGrantPath(path)
		if err != nil || real != path {
			t.Fatalf("%s: shared denylist = %q, %v; want only the model rule to decide", name, real, err)
		}
		agentRefused(t, f.h.runner.ownerGrantDirCheck(path, real), http.StatusForbidden, "provider credential store is protected")
		_, err = f.h.runner.AgentGrant(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(path)})
		agentRefused(t, err, http.StatusForbidden, "provider credential store is protected")
		if n := len(f.h.state(f.lead).Approvals); n != 0 {
			t.Fatalf("%s showed %d cards", name, n)
		}
	}
	f.untouched("model credential dirs", f.lead, f.child)
}

// TestOwnerGrantRefusesCacheSubtrees: the Owner directory rule refuses every
// subtree of the configured cache and of a different HOME-derived cache named
// only by the connection environment (proj content, indexes), not just the
// dashboard directory, before any card; recovery drops a grant resting on one
// and keeps an ordinary directory. The alternate cache is invisible to the
// shared canonicalGrantPath denylist, which checks only the configured cache.
func TestOwnerGrantRefusesCacheSubtrees(t *testing.T) {
	t.Parallel()
	home := ownerOutsideDir(t)
	h := ownerGrantHarness(t)
	h.opts.Config.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	ownerGrantStart(h, nil)
	f := &ownerGrantFixture{t: t, h: h}
	f.lead, f.caller = f.newLead(LeadOptions{PermissionLevel: PermissionWorkdirWrite})
	f.child = f.spawn(f.caller, "workdir-write")

	configured, err := wsstate.CacheRoot(wsstate.Options{CacheHome: h.opts.Config.CacheHome})
	if err != nil {
		t.Fatal(err)
	}
	alternate := filepath.Join(home, ".cache", wsstate.DefaultCacheDirName)
	if alternate == configured {
		t.Fatal("configured and HOME-derived cache roots must differ")
	}
	paths := map[string]string{}
	for name, dir := range map[string]string{
		"configured proj":       filepath.Join(configured, "proj", "key", "shared"),
		"alternate proj":        filepath.Join(alternate, "proj", "key", "shared"),
		"alternate proj parent": filepath.Join(alternate, "proj"),
		"alternate index":       filepath.Join(alternate, "index"),
		"alternate dashboard":   filepath.Join(alternate, "dashboard"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		paths[name] = dir
	}
	link := filepath.Join(ownerOutsideDir(t), "link-to-proj")
	if err := os.Symlink(paths["alternate proj"], link); err != nil {
		t.Skip(err)
	}
	paths["link to alternate proj"] = link

	good := ownerOutsideDir(t)
	for name, path := range paths {
		t.Run(name, func(t *testing.T) {
			real, err := filepath.EvalSymlinks(path)
			if err != nil {
				t.Fatal(err)
			}
			agentRefused(t, h.runner.ownerGrantDirCheck(path, real), http.StatusForbidden, "daemon state is read-only")
			for _, set := range [][]string{{path}, {good, path}} {
				_, err := h.runner.AgentGrant(context.Background(), f.caller, AgentGrantRequest{Address: AgentAddress(f.child), ExtraPaths: writeGrant(set...)})
				if status := requestStatus(err); status != http.StatusForbidden {
					t.Fatalf("%v: err = %v (status %d)", set, err, status)
				}
				if n := len(h.state(f.lead).Approvals); n != 0 {
					t.Fatalf("%v showed %d cards", set, n)
				}
			}
			if h.runner.ownerGrantPathsIntact(capabilityGrant{ID: "g1", By: ownerGrantBy, Paths: writeGrant(real)}) {
				t.Fatalf("recovery kept an owner grant on %s", path)
			}
		})
	}
	if !h.runner.ownerGrantPathsIntact(capabilityGrant{ID: "g2", By: ownerGrantBy, Paths: writeGrant(good)}) {
		t.Fatalf("recovery dropped an ordinary directory %s", good)
	}
	f.untouched("cache subtree gates", f.lead, f.child)
}
