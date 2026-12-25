package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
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
			refused("legacy-derived lead", legacy, legacyCaller, legacyChild, 403, "explicitly selected workdir-write", `"Workdir write"`, `"Permission level"`, "dashboard")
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
				if n := len(f.h.state(f.lead).Approvals); n != 0 {
					t.Fatalf("%v showed %d cards", paths, n)
				}
			}
		})
	}
	f.untouched("directory gates", f.lead, f.child)
}
