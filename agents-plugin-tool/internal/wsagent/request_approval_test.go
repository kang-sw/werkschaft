package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// approvalFixture is the broker over an unstarted runner: a top-level lead
// that holds slot and is mid-turn, so a prompt reaches it, and its writable
// child. Notices stay in the inboxes, and only the test moves time.
type approvalFixture struct {
	*curlJobFixture
	slot string
}

func newApprovalFixture(t *testing.T) *approvalFixture {
	t.Helper()
	f := &approvalFixture{curlJobFixture: newCurlJobFixture(t, "lead"), slot: curlSlotTestID(1)}
	lead := f.r.resident("lead")
	lead.curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = []string{f.slot} })
	lead.setStatus(func() { lead.turn = true })
	f.child("child", "lead")
	t.Cleanup(func() {
		f.r.denyApprovalsForShutdown()
		f.r.finishApprovals()
	})
	return f
}

func (f *approvalFixture) child(id, parent string) *conv {
	f.t.Helper()
	c := curlTestConv(f.t, f.r, Record{ReplyID: id, Label: id + " label", Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent}}, PermissionWorkdirWrite)
	c.inbox = wsinbox.Dir(c.dir)
	c.live = newLiveWriter(c.dir, "key-"+id, c.rec.Backend, f.clock.Now, io.Discard)
	return c
}

func approvalTestAsk(slot, digest string) wsdashboard.CurlApproval {
	return wsdashboard.CurlApproval{
		Facts:  wsdashboard.CurlApprovalFacts{SlotID: slot, SlotName: "api", Generation: 1, Method: "GET", Target: "https://example.test/a", HasQuery: true},
		Digest: digest, Delegable: true, Current: func() bool { return true },
	}
}

// askApproval is what a prepared ws/curl request of owner does.
func askApproval(r *Runner, owner string, gen uint64, a wsdashboard.CurlApproval) (wsdashboard.CurlApprovalResult, error) {
	session, err := r.curlJobSession(owner, gen)
	if err != nil {
		return wsdashboard.CurlApprovalResult{}, err
	}
	if session.RequestApproval == nil {
		return wsdashboard.CurlApprovalResult{}, errors.New("the session cannot ask for an approval")
	}
	return session.RequestApproval(a)
}

// pendingApproval requires that asking leaves a pending request, never a grant.
func pendingApproval(t *testing.T, r *Runner, owner string, gen uint64, a wsdashboard.CurlApproval) string {
	t.Helper()
	res, err := askApproval(r, owner, gen, a)
	if err != nil || res.PendingID == "" || res.Granted != nil || res.Release != nil {
		t.Fatalf("ask %s = %+v, %v, want pending", a.Digest, res, err)
	}
	return res.PendingID
}

func (f *approvalFixture) pending(owner, digest string) string {
	f.t.Helper()
	return pendingApproval(f.t, f.r, owner, 0, approvalTestAsk(f.slot, digest))
}

// granted requires that asking consumes an approval.
func (f *approvalFixture) granted(owner, digest string) wsdashboard.CurlApprovalResult {
	f.t.Helper()
	res, err := askApproval(f.r, owner, 0, approvalTestAsk(f.slot, digest))
	if err != nil || res.PendingID != "" || res.Granted == nil || res.Release == nil || !res.Granted(f.slot) {
		f.t.Fatalf("ask %s = %+v, %v, want a grant", digest, res, err)
	}
	return res
}

// approvalOpen is the broker's own record of id, nil once it is over.
func approvalOpen(r *Runner, id string) *approvalRecord {
	r.approvals.mu.Lock()
	defer r.approvals.mu.Unlock()
	for rec := range r.approvals.open {
		if rec.id == id {
			return rec
		}
	}
	return nil
}

func approvalStageOf(r *Runner, id string) (approvalStage, time.Time, bool) {
	rec := approvalOpen(r, id)
	if rec == nil {
		return 0, time.Time{}, false
	}
	r.approvals.mu.Lock()
	defer r.approvals.mu.Unlock()
	return rec.stage, rec.deadline, rec.holding
}

func requireApprovalStage(t *testing.T, r *Runner, id string, want approvalStage) {
	t.Helper()
	if got, _, _ := approvalStageOf(r, id); got != want {
		t.Fatalf("%s is at stage %d, want %d", id, got, want)
	}
}

// awaitApprovalOver waits until id's goroutine ended: nothing of it follows.
func awaitApprovalOver(t *testing.T, r *Runner, id string) {
	t.Helper()
	wstestutil.Wait(t, "approval "+id+" over", func() (bool, string) {
		stage, _, _ := approvalStageOf(r, id)
		return stage == 0, fmt.Sprintf("stage %d", stage)
	})
}

// awaitApprovalUsable waits until the approved notice of id was admitted and
// its hold is gone.
func awaitApprovalUsable(t *testing.T, r *Runner, id string) {
	t.Helper()
	wstestutil.Wait(t, "approval "+id+" told", func() (bool, string) {
		stage, _, holding := approvalStageOf(r, id)
		return stage == approvalApproved && !holding, fmt.Sprintf("stage %d holding %v", stage, holding)
	})
}

type approvalTestNotice struct {
	ID     string `json:"approval_id"`
	State  string `json:"state"`
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// approvalNoticeOf reads the metadata line of a notice text.
func approvalNoticeOf(text string) (approvalTestNotice, bool) {
	var n approvalTestNotice
	_, rest, ok := strings.Cut(text, "[ws approval] ")
	if !ok || json.NewDecoder(strings.NewReader(rest)).Decode(&n) != nil {
		return approvalTestNotice{}, false
	}
	return n, true
}

// systemTexts are the daemon notices owner's inbox holds. Mail is not one,
// whatever its text claims.
func (f *approvalFixture) systemTexts(owner string) []string {
	f.t.Helper()
	held, err := wsinbox.Held(f.r.resident(owner).inbox)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, rec := range held {
		if rec.Entry.SystemNotice && rec.Entry.Steer {
			out = append(out, strings.Join(rec.Entry.Parts, "\n"))
		}
	}
	return out
}

// told are the states owner was told about id, in no order.
func (f *approvalFixture) told(owner, id string) []string {
	f.t.Helper()
	states := []string{}
	for _, text := range f.systemTexts(owner) {
		if n, ok := approvalNoticeOf(text); ok && n.ID == id {
			if n.Kind != curlApprovalKind || (n.State == "approved") != (n.Reason == "") {
				f.t.Fatalf("notice = %+v", n)
			}
			states = append(states, n.State)
		}
	}
	slices.Sort(states)
	return states
}

func (f *approvalFixture) requireTold(owner, id string, want ...string) {
	f.t.Helper()
	if got := f.told(owner, id); !slices.Equal(got, want) {
		f.t.Fatalf("%s was told %v about %s, want %v", owner, got, id, want)
	}
}

func (f *approvalFixture) requireHolds(owner string, want int) {
	f.t.Helper()
	if n := f.r.ExecLiveCounts()[owner]; n != want {
		f.t.Fatalf("%s is held by %d waits, want %d", owner, n, want)
	}
}

// awaitPrompt waits until id's request reached approver's inbox.
func (f *approvalFixture) awaitPrompt(approver, id string) string {
	f.t.Helper()
	var prompt string
	wstestutil.Wait(f.t, "approval prompt "+id, func() (bool, string) {
		for _, text := range f.systemTexts(approver) {
			if strings.Contains(text, "[ws approval request "+id+"]") {
				prompt = text
			}
		}
		return prompt != "", "no prompt"
	})
	return prompt
}

func ownerApprovalIDs(r *Runner) []string {
	ids := []string{}
	for _, card := range r.PendingOwnerApprovals() {
		ids = append(ids, card.ID)
	}
	return ids
}

func (f *approvalFixture) awaitOwner(id string) {
	f.t.Helper()
	wstestutil.Wait(f.t, id+" passed to the user", func() (bool, string) {
		ids := ownerApprovalIDs(f.r)
		return slices.Contains(ids, id), fmt.Sprint(ids)
	})
}

func (f *approvalFixture) approve(id string) {
	f.t.Helper()
	if err := f.r.DecideAncestorApproval("lead", 0, id, true); err != nil {
		f.t.Fatal(err)
	}
	awaitApprovalUsable(f.t, f.r, id)
}

func TestRequestApprovalRouting(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		setup    func(*approvalFixture)
		edit     func(*wsdashboard.CurlApproval)
		ancestor bool
	}{
		"delegable slot the lead holds": {ancestor: true},
		"delegable shared slot": {ancestor: true,
			setup: func(f *approvalFixture) {
				f.r.resident("lead").curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = nil })
			},
			edit: func(a *wsdashboard.CurlApproval) { a.Shared = true }},
		"slot that is not delegable":        {edit: func(a *wsdashboard.CurlApproval) { a.Delegable = false }},
		"shared slot that is not delegable": {edit: func(a *wsdashboard.CurlApproval) { a.Delegable, a.Shared = false, true }},
		"unreadable delegation":             {edit: func(a *wsdashboard.CurlApproval) { a.Facts.MetadataUnavailable = true }},
		"lead without the grant": {setup: func(f *approvalFixture) {
			f.r.resident("lead").curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = []string{curlSlotTestID(2)} })
		}},
		"read-only lead": {setup: func(f *approvalFixture) {
			if err := f.r.writePermissionSelection("lead", f.r.resident("lead").dir, PermissionReadOnly); err != nil {
				f.t.Error(err)
			}
		}},
		"closed lead": {setup: func(f *approvalFixture) {
			f.r.resident("lead").curlTestEdit(func(rec *Record) { rec.ClosedAt = "closed" })
		}},
		"companion lead": {setup: func(f *approvalFixture) {
			f.r.resident("lead").curlTestEdit(func(rec *Record) { rec.CompanionRole = companionRoleWork })
		}},
		"detached parent without a record": {setup: func(f *approvalFixture) {
			f.r.resident("child").curlTestEdit(func(rec *Record) { rec.Parent = &ParentRef{Kind: ParentLead, ReplyID: "unhosted"} })
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApprovalFixture(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			ask := approvalTestAsk(f.slot, "digest-a")
			if tc.edit != nil {
				tc.edit(&ask)
			}
			id := pendingApproval(t, f.r, "child", 0, ask)
			f.requireHolds("child", 1)
			if !tc.ancestor {
				cards := f.r.PendingOwnerApprovals()
				if len(cards) != 1 || cards[0].ID != id || cards[0].Requester != "child" || cards[0].Label != "child label" || cards[0].Kind != curlApprovalKind || cards[0].Scope != f.slot || cards[0].Digest != "digest-a" {
					t.Fatalf("cards = %+v", cards)
				}
				var facts wsdashboard.CurlApprovalFacts
				if err := json.Unmarshal(cards[0].Facts, &facts); err != nil || facts != ask.Facts {
					t.Fatalf("facts = %s, %v", cards[0].Facts, err)
				}
				if err := f.r.DecideAncestorApproval("lead", 0, id, true); err != errApprovalNotOpen {
					t.Fatalf("the lead answered the user's request: %v", err)
				}
				if err := f.r.DecideOwnerApproval(id, true); err != nil {
					t.Fatal(err)
				}
				awaitApprovalUsable(t, f.r, id)
				if texts := f.systemTexts("lead"); len(texts) != 0 {
					t.Fatalf("the lead was asked: %q", texts)
				}
			} else {
				if ids := ownerApprovalIDs(f.r); len(ids) != 0 {
					t.Fatalf("the user was asked: %v", ids)
				}
				prompt := f.awaitPrompt("lead", id)
				for _, want := range []string{"digest-a", f.slot, "https://example.test/a", AgentAddress("child")} {
					if !strings.Contains(prompt, want) {
						t.Fatalf("prompt lacks %q: %s", want, prompt)
					}
				}
				if err := f.r.DecideOwnerApproval(id, true); err != errApprovalNotOpen {
					t.Fatalf("the user route answered the lead's request: %v", err)
				}
				f.approve(id)
			}
			f.requireTold("child", id, "approved")
			f.requireHolds("child", 0)
			res, err := askApproval(f.r, "child", 0, ask)
			if err != nil || res.Granted == nil || !res.Granted(f.slot) || res.Granted(curlSlotTestID(2)) || res.Granted("") {
				t.Fatalf("reissue = %+v, %v", res, err)
			}
			res.Release()
			if res.Granted(f.slot) {
				t.Fatal("a released approval still authorizes")
			}
		})
	}
}

func TestRequestApprovalOnlyWritableChildrenMayAsk(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	if s, err := f.r.curlJobSession("lead", 0); err != nil || s.RequestApproval != nil {
		t.Fatalf("a lead may ask itself: %v, %v", s.RequestApproval != nil, err)
	}
	session, err := f.r.curlJobSession("child", 0)
	if err != nil {
		t.Fatal(err)
	}
	child := f.r.resident("child")
	child.setStatus(func() { child.workerPermissionLevel = PermissionReadOnly })
	if res, err := session.RequestApproval(approvalTestAsk(f.slot, "d")); err == nil || res.PendingID != "" {
		t.Fatalf("a read-only child asked: %+v", res)
	}
	child.setStatus(func() { child.workerPermissionLevel = PermissionFull })
	child.curlTestEdit(func(rec *Record) { rec.OpenGen++ })
	if res, err := session.RequestApproval(approvalTestAsk(f.slot, "d")); err == nil || res.PendingID != "" {
		t.Fatalf("an earlier generation asked: %+v", res)
	}
	child.curlTestEdit(func(rec *Record) { rec.OpenGen-- })
	fences := f.r.fenceExec([]string{"child"})
	if res, err := session.RequestApproval(approvalTestAsk(f.slot, "d")); err == nil || res.PendingID != "" {
		t.Fatalf("a stopping child asked: %+v", res)
	}
	f.r.rollbackExec(fences, "child")
	long := approvalTestAsk(f.slot, "long")
	long.Facts.Target += strings.Repeat("x", approvalFactsCap)
	if res, err := session.RequestApproval(long); err == nil || res.PendingID != "" {
		t.Fatal("facts were accepted beyond what an approver is shown")
	}
	f.r.approvals.wg.Wait()
	f.requireHolds("child", 0)
	if texts := append(f.systemTexts("child"), f.systemTexts("lead")...); len(texts) != 0 || len(ownerApprovalIDs(f.r)) != 0 {
		t.Fatalf("a refused request asked somebody: %q", texts)
	}
	f.pending("child", "d")
}

func TestRequestApprovalWalksTheAncestry(t *testing.T) {
	t.Parallel()
	t.Run("past ancestors that may not answer", func(t *testing.T) {
		f := newApprovalFixture(t)
		// A grant on a nested session gives it nothing to delegate.
		f.child("mid", "lead").curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = []string{f.slot} })
		f.child("low", "mid")
		id := f.pending("low", "d")
		f.awaitPrompt("lead", id)
		if texts := f.systemTexts("mid"); len(texts) != 0 {
			t.Fatalf("mid was asked: %q", texts)
		}
		if err := f.r.DecideAncestorApproval("mid", 0, id, true); err != errApprovalNotOpen {
			t.Fatalf("mid answered: %v", err)
		}
		f.approve(id)
		f.requireTold("low", id, "approved")
	})
	t.Run("to the nearest eligible one", func(t *testing.T) {
		f := newApprovalFixture(t)
		f.child("mid", "lead")
		f.child("low", "mid")
		var asked []string
		got, gen := f.r.approvalAncestor("low", func(id string) (uint64, bool) {
			asked = append(asked, id)
			return 7, true
		})
		if got != "mid" || gen != 7 || !slices.Equal(asked, []string{"mid"}) {
			t.Fatalf("nearest = %q gen %d after %v", got, gen, asked)
		}
	})
	t.Run("through a cycle to the user", func(t *testing.T) {
		f := newApprovalFixture(t)
		f.child("a", "b")
		f.child("b", "a")
		f.child("self", "self")
		want := []string{f.pending("a", "d"), f.pending("self", "d")}
		if ids := ownerApprovalIDs(f.r); !slices.Equal(ids, want) {
			t.Fatalf("user queue = %v, want %v", ids, want)
		}
	})
}

func TestRequestApprovalEscalatesToTheUser(t *testing.T) {
	t.Parallel()
	for name, escalate := range map[string]func(*approvalFixture, string){
		"no answer in time": func(f *approvalFixture, id string) {
			f.awaitPrompt("lead", id)
			f.clock.advance(approvalAncestorWait)
			f.timers.fire(f.t, approvalAncestorWait)
		},
		"ancestor closed": func(f *approvalFixture, id string) {
			f.awaitPrompt("lead", id)
			f.r.resident("lead").curlTestEdit(func(rec *Record) { rec.ClosedAt, rec.OpenGen = "closed", 1 })
			f.r.dropCurlJobs("lead", 1)
		},
		"ancestor lost the grant": func(f *approvalFixture, id string) {
			f.awaitPrompt("lead", id)
			f.r.curlSlotsRevoked("lead", []string{f.slot}, nil)
		},
		"ancestor lost its access unnoticed": func(f *approvalFixture, id string) {
			f.awaitPrompt("lead", id)
			if err := f.r.writePermissionSelection("lead", f.r.resident("lead").dir, PermissionReadOnly); err != nil {
				f.t.Fatal(err)
			}
			if err := f.r.DecideAncestorApproval("lead", 0, id, true); err != errApprovalAuthority {
				f.t.Fatalf("answer without access = %v", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newApprovalFixture(t)
			id := f.pending("child", "d")
			escalate(f, id)
			f.awaitOwner(id)
			f.requireHolds("child", 1)
			for _, approve := range []bool{true, false} {
				if err := f.r.DecideAncestorApproval("lead", 0, id, approve); err != errApprovalNotOpen {
					t.Fatalf("late answer = %v", err)
				}
			}
			if again := f.pending("child", "d"); again != id {
				t.Fatalf("the passed-on request was opened again as %s", again)
			}
			if err := f.r.DecideOwnerApproval(id, false); err != nil {
				t.Fatal(err)
			}
			awaitApprovalOver(t, f.r, id)
			f.requireTold("child", id, "denied")
			f.requireHolds("child", 0)
			if n := len(f.systemTexts("lead")); n != 1 {
				t.Fatalf("the lead was sent %d prompts", n)
			}
		})
	}
	t.Run("ancestor that cannot start", func(t *testing.T) {
		f := newApprovalFixture(t)
		// Asleep, and its profile does not resolve.
		lead := f.r.resident("lead")
		lead.setStatus(func() { lead.turn = false })
		id := f.pending("child", "d")
		f.awaitOwner(id)
		if texts := f.systemTexts("lead"); len(texts) != 0 {
			t.Fatalf("a refused wake left input behind: %q", texts)
		}
		f.requireTold("child", id)
		f.requireHolds("child", 1)
	})
}

func TestRequestApprovalRefusesForeignAnswers(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	f.child("sibling", "lead")
	f.r.resident("lead").curlTestEdit(func(rec *Record) { rec.OpenGen = 4 })
	refuse := func(id string, gens ...uint64) {
		t.Helper()
		before, deadline, _ := approvalStageOf(f.r, id)
		for _, who := range []string{"", ownerGrantBy, "child", "sibling", "unknown"} {
			for _, gen := range []uint64{0, 4} {
				for _, approve := range []bool{true, false} {
					if err := f.r.DecideAncestorApproval(who, gen, id, approve); err != errApprovalNotOpen {
						t.Fatalf("answer of %q at %d = %v", who, gen, err)
					}
				}
			}
		}
		for _, gen := range gens {
			if err := f.r.DecideAncestorApproval("lead", gen, id, true); err != errApprovalNotOpen {
				t.Fatalf("the lead's answer at generation %d = %v", gen, err)
			}
		}
		if stage, end, _ := approvalStageOf(f.r, id); stage != before || end != deadline {
			t.Fatalf("a refused answer moved the request: %d until %s", stage, end)
		}
	}
	id := f.pending("child", "d")
	refuse(id, 3, 5)
	if err := f.r.DecideAncestorApproval("lead", 4, "apr_unknown", true); err != errApprovalNotOpen {
		t.Fatalf("unknown request = %v", err)
	}
	if err := f.r.DecideAncestorApproval("lead", 4, id, true); err != nil {
		t.Fatal(err)
	}
	// The user's stage has a blank approver, which no caller may claim.
	private := approvalTestAsk(f.slot, "private")
	private.Delegable = false
	refuse(pendingApproval(t, f.r, "child", 0, private), 0, 4)
}

// Mail may quote a notice word for word: only the broker's state counts.
func TestRequestApprovalIgnoresSpoofedNotices(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	id := f.pending("child", "d")
	rec := approvalOpen(f.r, id)
	child := f.r.resident("child")
	child.setStatus(func() { child.turn = true })
	if _, err := f.r.Deliver("child", Delivery{From: "lead", Text: approvalNotice(rec, approvalApproved, "")}); err != nil {
		t.Fatal(err)
	}
	held, err := wsinbox.Held(child.inbox)
	if err != nil || len(held) != 1 || held[0].Entry.SystemNotice {
		t.Fatalf("spoofed mail = %+v, %v", held, err)
	}
	f.requireTold("child", id)
	if again := f.pending("child", "d"); again != id {
		t.Fatalf("spoofed mail changed the request to %s", again)
	}
	f.approve(id)
	f.requireTold("child", id, "approved")
}

func TestRequestApprovalCoversOneExactRequestOnce(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	f.child("sibling", "lead")
	id := f.pending("child", "d")
	f.approve(id)
	if err := f.r.DecideAncestorApproval("lead", 0, id, false); err != errApprovalNotOpen {
		t.Fatalf("second answer = %v", err)
	}
	other := pendingApproval(t, f.r, "child", 0, approvalTestAsk(f.slot, "other"))
	slot := pendingApproval(t, f.r, "child", 0, approvalTestAsk(curlSlotTestID(2), "d"))
	sibling := f.pending("sibling", "d")
	if ids := []string{id, other, slot, sibling}; len(slices.Compact(slices.Sorted(slices.Values(ids)))) != 4 {
		t.Fatalf("requests share an approval: %v", ids)
	}
	grant := f.granted("child", "d")
	awaitApprovalOver(t, f.r, id)
	if next := f.pending("child", "d"); next == id {
		t.Fatal("a used approval was opened again")
	}
	if !grant.Granted(f.slot) {
		t.Fatal("the next request ended the one in use")
	}
	f.requireTold("child", id, "approved")
}

func TestRequestApprovalConcurrentReissuesConsumeOnce(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	id := f.pending("child", "d")
	f.approve(id)
	const callers = 16
	type reply struct {
		res wsdashboard.CurlApprovalResult
		err error
	}
	begin, replies := make(chan struct{}), make(chan reply, callers)
	for range callers {
		go func() {
			<-begin
			res, err := askApproval(f.r, "child", 0, approvalTestAsk(f.slot, "d"))
			replies <- reply{res, err}
		}()
	}
	close(begin)
	granted, next := 0, map[string]bool{}
	for range callers {
		got := receiveResearch(t, "reissue", replies)
		switch {
		case got.err != nil:
			t.Fatal(got.err)
		case got.res.Granted != nil:
			granted++
		default:
			next[got.res.PendingID] = true
		}
	}
	if granted != 1 || len(next) != 1 || next[id] {
		t.Fatalf("grants = %d, new requests = %v", granted, next)
	}
}

func TestRequestApprovalDenialIsFinal(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	for _, by := range []string{"lead", "user"} {
		ask := approvalTestAsk(f.slot, "by "+by)
		decide := func(id string, approve bool) error { return f.r.DecideAncestorApproval("lead", 0, id, approve) }
		if by == "user" {
			ask.Delegable, decide = false, f.r.DecideOwnerApproval
		}
		id := pendingApproval(t, f.r, "child", 0, ask)
		if err := decide(id, false); err != nil {
			t.Fatal(err)
		}
		awaitApprovalOver(t, f.r, id)
		f.requireTold("child", id, "denied")
		f.requireHolds("child", 0)
		if err := decide(id, true); err != errApprovalNotOpen {
			t.Fatalf("answer after a denial by the %s = %v", by, err)
		}
		// Asking again is a new request that carries nothing over.
		next := pendingApproval(t, f.r, "child", 0, ask)
		if next == id {
			t.Fatalf("a denial by the %s was opened again", by)
		}
		if err := decide(id, true); err != errApprovalNotOpen {
			t.Fatalf("the denied ID answered for the new request: %v", err)
		}
		if err := decide(next, false); err != nil {
			t.Fatal(err)
		}
		awaitApprovalOver(t, f.r, next)
	}
	if ids := ownerApprovalIDs(f.r); len(ids) != 0 {
		t.Fatalf("a denial went on to the user: %v", ids)
	}
}

func TestRequestApprovalDeadlinesAreNeverRenewed(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	id := f.pending("child", "d")
	f.awaitPrompt("lead", id)
	step := func(stage approvalStage, wait time.Duration) {
		t.Helper()
		f.timers.awaitArmed(t, wait, 1)
		_, deadline, _ := approvalStageOf(f.r, id)
		if want := f.clock.Now().Add(wait); !deadline.Equal(want) {
			t.Fatalf("stage %d ends at %s, want %s", stage, deadline, want)
		}
		f.clock.advance(wait - time.Nanosecond)
		if again := f.pending("child", "d"); again != id {
			t.Fatalf("duplicate = %s", again)
		}
		if _, now, _ := approvalStageOf(f.r, id); !now.Equal(deadline) {
			t.Fatal("a duplicate renewed the deadline")
		}
		requireApprovalStage(t, f.r, id, stage)
		f.clock.advance(time.Nanosecond)
	}
	step(approvalAtAncestor, approvalAncestorWait)
	// At its deadline the answer is too late even before the timer runs.
	if err := f.r.DecideAncestorApproval("lead", 0, id, true); err != errApprovalNotOpen {
		t.Fatalf("answer at the deadline = %v", err)
	}
	f.timers.fire(t, approvalAncestorWait)
	f.awaitOwner(id)
	step(approvalAtOwner, approvalOwnerWait)
	if err := f.r.DecideOwnerApproval(id, true); err != errApprovalNotOpen {
		t.Fatalf("the user's answer at the deadline = %v", err)
	}
	f.requireTold("child", id)
	f.timers.fire(t, approvalOwnerWait)
	awaitApprovalOver(t, f.r, id)
	f.requireTold("child", id, "expired")
	f.requireHolds("child", 0)
	if next := f.pending("child", "d"); next == id {
		t.Fatal("an expired request was opened again")
	}
}

func TestRequestApprovalUnusedApprovalExpiresOnce(t *testing.T) {
	t.Parallel()
	for _, seen := range []string{"timer", "reissue"} {
		t.Run("by "+seen, func(t *testing.T) {
			f := newApprovalFixture(t)
			id := f.pending("child", "d")
			f.approve(id)
			f.timers.awaitArmed(t, approvalUseWait, 1)
			f.clock.advance(approvalUseWait)
			if seen == "timer" {
				f.timers.fire(t, approvalUseWait)
			} else if next := f.pending("child", "d"); next == id {
				t.Fatal("an expired approval was reused")
			}
			awaitApprovalOver(t, f.r, id)
			f.requireTold("child", id, "approved", "expired")
		})
	}
	t.Run("not after use", func(t *testing.T) {
		f := newApprovalFixture(t)
		id := f.pending("child", "d")
		f.approve(id)
		f.timers.awaitArmed(t, approvalUseWait, 1)
		f.clock.advance(approvalUseWait - time.Nanosecond)
		grant := f.granted("child", "d")
		awaitApprovalOver(t, f.r, id)
		f.timers.awaitArmed(t, approvalUseWait, 0)
		f.clock.advance(approvalUseWait)
		if !grant.Granted(f.slot) {
			t.Fatal("the use deadline ended a request in flight")
		}
		f.requireTold("child", id, "approved")
	})
}

func TestRequestApprovalCaps(t *testing.T) {
	t.Parallel()
	refused := func(f *approvalFixture, owner, digest string) {
		f.t.Helper()
		if res, err := askApproval(f.r, owner, 0, approvalTestAsk(f.slot, digest)); err == nil || res.PendingID != "" || res.Granted != nil {
			f.t.Fatalf("excess request = %+v, %v", res, err)
		}
	}
	t.Run("per requester", func(t *testing.T) {
		f := newApprovalFixture(t)
		f.child("sibling", "lead")
		var ids []string
		for i := range 8 {
			ids = append(ids, f.pending("child", fmt.Sprint(i)))
		}
		f.requireHolds("child", 8)
		refused(f, "child", "excess")
		// Duplicates are answered before the cap; other sessions have room.
		if again := f.pending("child", "0"); again != ids[0] {
			t.Fatalf("duplicate at the cap = %s", again)
		}
		f.pending("sibling", "0")
		// An approval keeps its place until it is used or gone.
		f.approve(ids[0])
		f.requireHolds("child", 7)
		refused(f, "child", "excess")
		f.granted("child", "0")
		f.pending("child", "after use")
		refused(f, "child", "excess")
		if err := f.r.DecideAncestorApproval("lead", 0, ids[1], false); err != nil {
			t.Fatal(err)
		}
		f.pending("child", "after denial")
		refused(f, "child", "excess")
		// An approval past its deadline frees its place before its timer.
		f.approve(ids[2])
		f.clock.advance(approvalUseWait)
		f.pending("child", "after expiry")
		refused(f, "child", "excess")
	})
	t.Run("global", func(t *testing.T) {
		f := newApprovalFixture(t)
		var first string
		for _, owner := range []string{"a", "b", "c", "d"} {
			f.child(owner, "lead")
			for i := range 8 {
				id := f.pending(owner, fmt.Sprint(i))
				if first == "" {
					first = id
				}
			}
		}
		refused(f, "child", "excess")
		if again := f.pending("a", "0"); again != first {
			t.Fatalf("duplicate at the global cap = %s", again)
		}
		f.approve(first)
		refused(f, "child", "excess")
		f.granted("a", "0")
		f.pending("child", "after use")
		refused(f, "a", "excess")
	})
}

func TestRequestApprovalInvalidation(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	other := approvalTestAsk(curlSlotTestID(2), "other")
	otherID := pendingApproval(t, f.r, "child", 0, other)
	used := f.pending("child", "used")
	f.approve(used)
	grant := f.granted("child", "used")
	approved, waiting := f.pending("child", "approved"), f.pending("child", "waiting")
	f.approve(approved)
	f.r.InvalidateCurlApprovals(f.slot)
	if grant.Granted(f.slot) {
		t.Fatal("an invalidated approval still authorizes its request")
	}
	awaitApprovalOver(t, f.r, approved)
	awaitApprovalOver(t, f.r, waiting)
	f.requireTold("child", used, "approved")
	f.requireTold("child", approved, "approved", "denied")
	f.requireTold("child", waiting, "denied")
	for _, digest := range []string{"approved", "waiting"} {
		if id := f.pending("child", digest); id == approved || id == waiting {
			t.Fatal("an invalidated request was opened again")
		}
	}
	if again := pendingApproval(t, f.r, "child", 0, other); again != otherID {
		t.Fatal("another slot's request was invalidated")
	}

	// A binding that changed without a hook is caught at each use of it.
	changed := false
	ask := approvalTestAsk(f.slot, "bound")
	ask.Current = func() bool { return !changed }
	id := pendingApproval(t, f.r, "child", 0, ask)
	f.awaitPrompt("lead", id)
	changed = true
	if err := f.r.DecideAncestorApproval("lead", 0, id, true); err != errApprovalChanged {
		t.Fatalf("approval of a changed binding = %v", err)
	}
	awaitApprovalOver(t, f.r, id)
	f.requireTold("child", id, "denied")
	changed = false
	id = pendingApproval(t, f.r, "child", 0, ask)
	f.approve(id)
	changed = true
	if res, err := askApproval(f.r, "child", 0, ask); err != errApprovalChanged || res.Granted != nil {
		t.Fatalf("use after a change = %+v, %v", res, err)
	}
	awaitApprovalOver(t, f.r, id)
	f.requireTold("child", id, "approved", "denied")
}

func TestRequestApprovalLostApproverAccessIsFinal(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	lead := f.r.resident("lead")
	setGrants := func(ids ...string) { lead.curlTestEdit(func(rec *Record) { rec.CurlSlotGrants = ids }) }
	// Only the live check sees the loss here.
	id := f.pending("child", "used")
	f.approve(id)
	grant := f.granted("child", "used")
	setGrants()
	if grant.Granted(f.slot) {
		t.Fatal("the request outlived its approver's grant")
	}
	setGrants(f.slot)
	if grant.Granted(f.slot) {
		t.Fatal("a regrant revived the request")
	}
	// Lost between the approval and its use: the user is asked instead.
	id = f.pending("child", "unused")
	f.approve(id)
	setGrants()
	next := f.pending("child", "unused")
	if next == id {
		t.Fatal("the approval was kept without its approver's access")
	}
	if ids := ownerApprovalIDs(f.r); !slices.Equal(ids, []string{next}) {
		t.Fatalf("user queue = %v, want %s", ids, next)
	}
	awaitApprovalOver(t, f.r, id)
	f.requireTold("child", id, "approved", "denied")
	// A close and reopen of the approver ends what it approved before.
	setGrants(f.slot)
	id = f.pending("child", "reopened")
	f.approve(id)
	grant = f.granted("child", "reopened")
	lead.curlTestEdit(func(rec *Record) { rec.OpenGen++ })
	if grant.Granted(f.slot) {
		t.Fatal("the request outlived its approver's open generation")
	}
}

func TestRequestApprovalStopAndCloseWithdrawSilently(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*approvalFixture){
		"stop":  func(f *approvalFixture) { f.r.stopCurlJobs("child") },
		"close": func(f *approvalFixture) { f.r.dropCurlJobs("child", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newApprovalFixture(t)
			f.child("sibling", "lead")
			sibling := f.pending("sibling", "d")
			used := f.pending("child", "used")
			f.approve(used)
			grant := f.granted("child", "used")
			approved, waiting := f.pending("child", "approved"), f.pending("child", "waiting")
			f.approve(approved)
			f.awaitPrompt("lead", waiting)
			end(f)
			if grant.Granted(f.slot) {
				t.Fatal("the ended session kept its approval")
			}
			for _, id := range []string{approved, waiting} {
				if err := f.r.DecideAncestorApproval("lead", 0, id, true); err != errApprovalNotOpen {
					t.Fatalf("answer after the %s = %v", name, err)
				}
				awaitApprovalOver(t, f.r, id)
			}
			f.requireTold("child", used, "approved")
			f.requireTold("child", approved, "approved")
			f.requireTold("child", waiting)
			f.requireHolds("child", 0)
			requireApprovalStage(t, f.r, sibling, approvalAtAncestor)
			if id := f.pending("child", "approved"); id == approved {
				t.Fatal("a withdrawn approval was opened again")
			}
		})
	}
}

func TestRequestApprovalShutdownDeniesEveryRequest(t *testing.T) {
	t.Parallel()
	f := newApprovalFixture(t)
	private := approvalTestAsk(f.slot, "private")
	private.Delegable = false
	approved := f.pending("child", "approved")
	f.approve(approved)
	ids := []string{f.pending("child", "waiting"), pendingApproval(t, f.r, "child", 0, private)}
	f.awaitPrompt("lead", ids[0])
	f.r.denyApprovalsForShutdown()
	f.r.finishApprovals()
	for _, id := range ids {
		f.requireTold("child", id, "denied")
	}
	f.requireTold("child", approved, "approved", "denied")
	f.requireHolds("child", 0)
	if ids := ownerApprovalIDs(f.r); len(ids) != 0 {
		t.Fatalf("user queue after shutdown = %v", ids)
	}
	for _, digest := range []string{"approved", "late"} {
		if res, err := askApproval(f.r, "child", 0, approvalTestAsk(f.slot, digest)); err == nil || res.PendingID != "" || res.Granted != nil {
			t.Fatalf("request during shutdown = %+v, %v", res, err)
		}
	}
}

// A decision whose notice cannot be delivered yet keeps holding the child, and
// is told once.
func TestRequestApprovalHoldsUntilTheNoticeIsAccepted(t *testing.T) {
	t.Parallel()
	for _, approve := range []bool{true, false} {
		t.Run(fmt.Sprintf("approve=%v", approve), func(t *testing.T) {
			f := newApprovalFixture(t)
			id := f.pending("child", "d")
			f.pending("child", "still waiting")
			held := &curlChildFixture{t: t, h: &harness{runner: f.r}, id: "child"}
			allow := held.deferDelivery()
			t.Cleanup(allow)
			// Both prompts are out, so the decision is the next event.
			f.timers.awaitArmed(t, approvalAncestorWait, 2)
			if err := f.r.DecideAncestorApproval("lead", 0, id, approve); err != nil {
				t.Fatal(err)
			}
			f.timers.awaitArmed(t, curlNoticeRetryMin, 1)
			f.requireHolds("child", 2)
			f.timers.fire(t, curlNoticeRetryMin)
			f.timers.awaitArmed(t, 2*curlNoticeRetryMin, 1)
			f.requireTold("child", id)
			f.requireHolds("child", 2)
			allow()
			f.timers.fire(t, 2*curlNoticeRetryMin)
			if approve {
				awaitApprovalUsable(t, f.r, id)
				f.requireTold("child", id, "approved")
			} else {
				awaitApprovalOver(t, f.r, id)
				f.requireTold("child", id, "denied")
			}
			// The other request still waits.
			f.requireHolds("child", 1)
		})
	}
}
