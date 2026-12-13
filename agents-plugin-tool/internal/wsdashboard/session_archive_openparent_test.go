package wsdashboard

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

// (3789)=a: closed subagents and dead-binding workers of an open parent detach
// on their own unless a hard or static pin holds them.
func TestArchiveTierOpenParentChild(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	base := archiveFacts{
		Session: Session{Registration: Registration{ReplyID: "child", Agent: true, Hosted: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339), EndedAt: now.Add(-47 * time.Hour).Format(time.RFC3339)}},
		Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead"},
	}
	cases := []struct {
		name   string
		change func(*archiveFacts)
		tier   int
	}{
		{"closed subagent", func(f *archiveFacts) {}, 1},
		{"dead-binding worker", func(f *archiveFacts) { f.Runtime.Closed = false; f.Runtime.Retired = true }, 1},
		{"retired mini of open lead", func(f *archiveFacts) {
			f.Runtime.Parent = ""
			f.Runtime.Closed = false
			f.Runtime.Retired = true
			f.Runtime.MiniOwnerReplyID = "lead"
		}, 5},
		{"mini owned by reverse link", func(f *archiveFacts) { f.MiniOwned = true }, 5},
		{"child_waiting", func(f *archiveFacts) {
			f.Runtime.Closed = false
			f.Session.EndedAt = ""
		}, 5},
		{"parked", func(f *archiveFacts) { f.Runtime.Closed = false; f.Session.EndedAt = ""; f.Runtime.Parked = true }, 0},
		// Static pins block an open-parent child (unlike (3729)=b).
		{"unread mail", func(f *archiveFacts) { f.Runtime.UnreadMail = 1 }, 5},
		{"pending reports", func(f *archiveFacts) { f.Runtime.PendingReports = 1 }, 5},
		{"open asks", func(f *archiveFacts) { f.Session.OpenAskIDs = "1" }, 5},
		{"open acks", func(f *archiveFacts) { f.Session.OpenAckIDs = "1" }, 5},
		{"policy", func(f *archiveFacts) { f.Session.CountPolicy = 1 }, 5},
		{"unheld acks", func(f *archiveFacts) { f.Session.CountUnheldAcks = 1 }, 5},
		// Hard pins.
		{"uncertain", func(f *archiveFacts) { f.Uncertain = true }, 5},
		{"unknown runtime", func(f *archiveFacts) { f.Runtime.Known = false }, 5},
		{"support", func(f *archiveFacts) { f.Support = true }, 5},
		{"companion", func(f *archiveFacts) { f.Runtime.CompanionRole = "mini" }, 5},
		{"resident", func(f *archiveFacts) { f.Runtime.Resident = true }, 5},
		{"exec live", func(f *archiveFacts) { f.Runtime.ExecLive = 1 }, 5},
		{"cron held", func(f *archiveFacts) { f.Runtime.CronHeld = true }, 5},
		{"cron scheduled", func(f *archiveFacts) { f.Runtime.CronScheduled = true }, 5},
		{"turn open", func(f *archiveFacts) { f.Runtime.TurnOpen = true }, 5},
		{"busy", func(f *archiveFacts) { f.Runtime.Busy = true }, 5},
		{"live registration", func(f *archiveFacts) {
			f.Session.EndedAt = ""
			f.Session.HeartbeatAt = now.Format(time.RFC3339)
		}, 5},
		{"admission cooldown", func(f *archiveFacts) { f.AdmittedAt = now.Add(-time.Hour) }, 5},
		{"promotion cooldown", func(f *archiveFacts) { f.Catalog.PromotedAt = now.Add(-time.Hour).UnixMilli() }, 5},
		// (3729)=b is unchanged for closed parents: static pins are exempt.
		{"closed parent ignores mail", func(f *archiveFacts) { f.ParentClosed = true; f.Runtime.UnreadMail = 1 }, 1},
		{"closed parent ignores reports", func(f *archiveFacts) { f.ParentClosed = true; f.Runtime.PendingReports = 1 }, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := base
			tc.change(&f)
			if got, why := classifyArchiveTier(f, now); got != tc.tier {
				t.Fatalf("tier %d (%s), want %d", got, why, tc.tier)
			}
		})
	}
}

func openParentFacts(now time.Time) map[string]archiveFacts {
	reg := func(id string, ended bool) Registration {
		r := Registration{ReplyID: id, Agent: true, Hosted: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
		if ended {
			r.EndedAt = now.Add(-47 * time.Hour).Format(time.RFC3339)
		}
		return r
	}
	lead := reg("lead", false)
	lead.HeartbeatAt = now.Format(time.RFC3339)
	return map[string]archiveFacts{
		"lead":     {Session: Session{Registration: lead}, Runtime: ArchiveRuntimeFacts{Known: true, Lead: true, MiniReplyID: "mini"}},
		"mini":     {Session: Session{Registration: reg("mini", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Retired: true, MiniOwnerReplyID: "lead"}},
		"c1":       {Session: Session{Registration: reg("c1", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead"}},
		"c1g":      {Session: Session{Registration: reg("c1g", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "c1"}},
		"c2":       {Session: Session{Registration: reg("c2", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead"}},
		"c2g":      {Session: Session{Registration: reg("c2g", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "c2", ExecLive: 1}},
		"worker":   {Session: Session{Registration: reg("worker", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Retired: true, Parent: "lead"}},
		"waiting":  {Session: Session{Registration: reg("waiting", false)}, Runtime: ArchiveRuntimeFacts{Known: true, Parent: "lead"}},
		"mailsub":  {Session: Session{Registration: reg("mailsub", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead", UnreadMail: 2}},
		"c3":       {Session: Session{Registration: reg("c3", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead", MiniReplyID: "c3mini"}},
		"c3mini":   {Session: Session{Registration: reg("c3mini", false)}, Runtime: ArchiveRuntimeFacts{Known: true, MiniOwnerReplyID: "c3", TurnOpen: true}},
		"reportsb": {Session: Session{Registration: reg("reportsb", true)}, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead", PendingReports: 1}},
	}
}

func groupMemberIDs(g archiveGroup) []string {
	var ids []string
	for _, m := range g.Members {
		ids = append(ids, m.ID)
	}
	sort.Strings(ids)
	return ids
}

// The open parent's Tier 5 pin does not spread down to an eligible child, but a
// live descendant or mini of the child still pins it; the detached group's
// closure is the child's own subtree plus the single parent link.
func TestArchiveGroupsOpenParentTier1Closure(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	groups := buildArchiveGroups(openParentFacts(now), now)
	got := map[string]archiveGroup{}
	for _, g := range groups {
		ids := groupMemberIDs(g)
		got[ids[0]] = g
	}
	if len(groups) != 2 {
		t.Fatalf("groups %v", got)
	}
	c1, ok := got["c1"]
	if !ok || !slices.Equal(groupMemberIDs(c1), []string{"c1", "c1g"}) || c1.parentLink != "lead" {
		t.Fatalf("c1 group %+v", c1)
	}
	closure := slices.Clone(c1.closure)
	sort.Strings(closure)
	if !slices.Equal(closure, []string{"c1", "c1g"}) {
		t.Fatalf("c1 closure %v, want own subtree only", closure)
	}
	w, ok := got["worker"]
	if !ok || !slices.Equal(groupMemberIDs(w), []string{"worker"}) || w.parentLink != "lead" {
		t.Fatalf("dead-binding worker group %+v", w)
	}
	for _, g := range groups {
		if g.Members[0].Row.Tier != 1 {
			t.Fatalf("group %v tier %d", groupMemberIDs(g), g.Members[0].Row.Tier)
		}
	}
	// (3729)=b unchanged: a closed lead's tree moves whole, static pins exempt.
	facts := openParentFacts(now)
	lead := facts["lead"]
	lead.Session.HeartbeatAt = ""
	lead.Session.EndedAt = now.Add(-46 * time.Hour).Format(time.RFC3339)
	lead.Runtime.Closed = true
	facts["lead"] = lead
	delete(facts, "c2g")
	delete(facts, "c3mini")
	facts["c3"] = archiveFacts{Session: facts["c3"].Session, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead"}}
	facts["waiting"] = archiveFacts{Session: facts["c1"].Session, Runtime: ArchiveRuntimeFacts{Known: true, Closed: true, Parent: "lead"}}
	groups = buildArchiveGroups(facts, now)
	total := 0
	for _, g := range groups {
		total += len(g.Members)
		if g.parentLink != "" || len(g.closure) != len(facts) {
			t.Fatalf("closed-parent group %v detached (link %q, closure %d)", groupMemberIDs(g), g.parentLink, len(g.closure))
		}
	}
	if total != len(facts) {
		t.Fatalf("closed-parent tree moved %d of %d", total, len(facts))
	}
}

type openParentRuntime struct {
	childTierRuntime
	project       string // an existing root: the index drops sessions of removed projects
	detachedFacts map[string]ArchiveRuntimeFacts
}

// ArchiveDetach models the runner forgetting a detached session; adoption
// restores it.
func (r *openParentRuntime) ArchiveDetach(id string) error {
	if err := r.childTierRuntime.ArchiveDetach(id); err != nil {
		return err
	}
	if r.detachedFacts == nil {
		r.detachedFacts = map[string]ArchiveRuntimeFacts{}
	}
	r.detachedFacts[id] = r.facts[id]
	delete(r.facts, id)
	return nil
}

func (r *openParentRuntime) AdoptArchived(id string) error {
	if f, ok := r.detachedFacts[id]; ok {
		r.facts[id] = f
		delete(r.detachedFacts, id)
	}
	return r.childTierRuntime.AdoptArchived(id)
}

func (r *openParentRuntime) ArchiveRelatedIDs(ids []string) []string {
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	var out []string
	for id, f := range r.facts {
		if set[f.Parent] || set[f.MiniOwnerReplyID] {
			out = append(out, id)
		}
	}
	for _, id := range ids {
		f := r.facts[id]
		for _, v := range []string{f.Parent, f.MiniOwnerReplyID, f.MiniReplyID} {
			if v != "" {
				out = append(out, v)
			}
		}
	}
	sort.Strings(out)
	return out
}

// openParentArchive builds a 500-session live (Tier 5) hot set plus the
// openParentFacts tree under an open, live lead.
func openParentArchive(t *testing.T) (*sessionArchive, *openParentRuntime) {
	t.Helper()
	a, _ := archiveMigrationFixture(t, 500)
	now := a.now()
	rt := &openParentRuntime{childTierRuntime: childTierRuntime{facts: map[string]ArchiveRuntimeFacts{}, busy: map[string]bool{}}, project: t.TempDir()}
	a.rt = rt
	a.layout.setArchivedProvider(catalogArchivedProvider(a.meta))
	for i := 0; i < 500; i++ {
		id := fmt.Sprintf("fixture%05d", i)
		shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: id, Project: rt.project, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339), HeartbeatAt: now.Format(time.RFC3339)}))
		a.idx.RefreshSession(id)
	}
	for id, f := range openParentFacts(now) {
		reg := f.Session.Registration
		reg.Project = rt.project
		shadowOK(t, WriteRegistration(a.dir, reg))
		a.idx.RefreshSession(id)
		rt.facts[id] = f.Runtime
	}
	a.idx.Settle()
	return a, rt
}

func archiveLocation(t *testing.T, a *sessionArchive, ids ...string) map[string]wsmeta.ArchiveLocation {
	t.Helper()
	rows, err := a.meta.CatalogGet(context.Background(), ids)
	shadowOK(t, err)
	out := map[string]wsmeta.ArchiveLocation{}
	for _, id := range ids {
		out[id] = rows[id].Location
	}
	return out
}

func TestArchiveEvictOpenParentTier1Detach(t *testing.T) {
	a, _ := openParentArchive(t)
	ctx := context.Background()
	// A ring pin (live hub owner) holds an otherwise eligible open-parent child.
	unpin := wslive.PinRing(wslive.RingDir(SessionDir(a.dir, "worker")))
	archiveCatalogHotForTest(t, a)
	moved, err := a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 1 {
		t.Fatalf("moved=%d, want only c1's subtree", moved)
	}
	loc := archiveLocation(t, a, "c1", "c1g", "worker", "lead", "mini", "waiting", "c2", "c2g", "mailsub", "reportsb", "c3", "c3mini")
	for id, want := range map[string]wsmeta.ArchiveLocation{
		"c1": wsmeta.ArchiveArchived, "c1g": wsmeta.ArchiveArchived,
		"worker": wsmeta.ArchiveHot, "lead": wsmeta.ArchiveHot, "mini": wsmeta.ArchiveHot, "waiting": wsmeta.ArchiveHot,
		"c2": wsmeta.ArchiveHot, "c2g": wsmeta.ArchiveHot, "mailsub": wsmeta.ArchiveHot, "reportsb": wsmeta.ArchiveHot,
		"c3": wsmeta.ArchiveHot, "c3mini": wsmeta.ArchiveHot,
	} {
		if loc[id] != want {
			t.Fatalf("%s location %q, want %q (%v)", id, loc[id], want, loc)
		}
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"c1"})
	shadowOK(t, err)
	if rows["c1"].Tier != 1 || len(rows["c1"].RowJSON) == 0 {
		t.Fatalf("archived row %+v", rows["c1"])
	}
	// Releasing the ring pin and notifying retries the dead-binding worker.
	unpin()
	a.notifyArchive("worker")
	moved, err = a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 1 || archiveLocation(t, a, "worker")["worker"] != wsmeta.ArchiveArchived {
		t.Fatalf("worker not archived after unpin: moved=%d", moved)
	}
	// Cold read and promotion parity: the open parent's child promotes back hot.
	promoted, err := a.Promote(ctx, "c1")
	shadowOK(t, err)
	if !promoted || !archiveExists(SessionDir(a.dir, "c1")) || archiveLocation(t, a, "c1")["c1"] != wsmeta.ArchiveHot {
		t.Fatal("open-parent child promotion")
	}
}

// Parking alone never proves cold eligibility: a parked, non-ended grandchild
// (open lead -> closed child -> parked child) pins its detachable parent, in
// the full build, the lane membership check and the indexed eviction path.
func TestArchiveOpenParentParkedGrandchildPinsSubtree(t *testing.T) {
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	parked := archiveFacts{
		Session: Session{Registration: Registration{ReplyID: "c1p", Agent: true, Hosted: true, RegisteredAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}},
		Runtime: ArchiveRuntimeFacts{Known: true, Parked: true, Parent: "c1"},
	}
	facts := openParentFacts(now)
	facts["c1p"] = parked
	for _, g := range buildArchiveGroups(facts, now) {
		for _, id := range groupMemberIDs(g) {
			if id == "c1" || id == "c1g" || id == "c1p" {
				t.Fatalf("group %v moves a subtree holding a parked, non-ended grandchild", groupMemberIDs(g))
			}
		}
	}
	if m := archiveGroupMembership(facts, now); m["c1"] || m["c1p"] || !m["worker"] {
		t.Fatalf("membership %v", m)
	}
	// An ended grandchild still moves with its detachable parent.
	ended := parked
	ended.Session.Registration.EndedAt = now.Add(-47 * time.Hour).Format(time.RFC3339)
	facts["c1p"] = ended
	if m := archiveGroupMembership(facts, now); !m["c1"] || !m["c1p"] {
		t.Fatalf("ended grandchild membership %v", m)
	}

	a, rt := openParentArchive(t)
	ctx := context.Background()
	reg := parked.Session.Registration
	reg.RegisteredAt = a.now().Add(-48 * time.Hour).Format(time.RFC3339)
	reg.Project = rt.project
	shadowOK(t, WriteRegistration(a.dir, reg))
	a.idx.RefreshSession("c1p")
	a.idx.Settle()
	rt.facts["c1p"] = parked.Runtime
	unpin := wslive.PinRing(wslive.RingDir(SessionDir(a.dir, "worker")))
	defer unpin()
	archiveCatalogHotForTest(t, a)
	moved, err := a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 0 {
		t.Fatalf("moved=%d, want the parked grandchild to pin c1's subtree", moved)
	}
	for id, loc := range archiveLocation(t, a, "c1", "c1g", "c1p") {
		if loc != wsmeta.ArchiveHot {
			t.Fatalf("%s location %q", id, loc)
		}
	}
}

// A pin gained after candidate selection is re-derived under the lane against
// the open parent; the (3729)=b exemption never applies to it.
func TestArchiveOpenParentRecheckUnderLane(t *testing.T) {
	cases := []struct {
		name  string
		mut   func(*testing.T, *sessionArchive, *openParentRuntime)
		abort bool
	}{
		{"unread mail", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			f := rt.facts["c1"]
			f.UnreadMail = 1
			rt.facts["c1"] = f
		}, true},
		{"pending reports", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			f := rt.facts["c1"]
			f.PendingReports = 1
			rt.facts["c1"] = f
		}, true},
		{"exec in subtree", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			f := rt.facts["c1g"]
			f.ExecLive = 1
			rt.facts["c1g"] = f
		}, true},
		{"reopened", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			f := rt.facts["c1"]
			f.Closed = false
			rt.facts["c1"] = f
		}, true},
		{"new subtree spawn", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			now := a.now()
			shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: "c1new", Project: rt.project, Agent: true, Hosted: true, RegisteredAt: now.Format(time.RFC3339)}))
			a.idx.RefreshSession("c1new")
			rt.facts["c1new"] = ArchiveRuntimeFacts{Known: true, Parent: "c1"}
		}, true},
		{"sibling spawn under open lead", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			now := a.now()
			shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: "sibnew", Project: rt.project, Agent: true, Hosted: true, RegisteredAt: now.Format(time.RFC3339)}))
			a.idx.RefreshSession("sibnew")
			rt.facts["sibnew"] = ArchiveRuntimeFacts{Known: true, Parent: "lead", Busy: true}
		}, false},
		{"open parent turn", func(t *testing.T, a *sessionArchive, rt *openParentRuntime) {
			f := rt.facts["lead"]
			f.TurnOpen = true
			rt.facts["lead"] = f
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, rt := openParentArchive(t)
			ctx := context.Background()
			// Only c1's subtree is eligible in this case.
			for _, id := range []string{"worker"} {
				f := rt.facts[id]
				f.Busy = true
				rt.facts[id] = f
			}
			archiveCatalogHotForTest(t, a)
			base := a.recheck
			once := false
			a.recheck = func(ctx context.Context, g archiveGroup, f map[string]ArchiveRuntimeFacts) error {
				if !once {
					once = true
					tc.mut(t, a, rt)
				}
				var ids []string
				for _, m := range g.Members {
					ids = append(ids, m.ID)
				}
				return base(ctx, g, rt.ArchiveFacts(ids))
			}
			moved, err := a.evictPass(ctx)
			shadowOK(t, err)
			loc := archiveLocation(t, a, "c1", "c1g")
			if tc.abort {
				if moved != 0 || loc["c1"] != wsmeta.ArchiveHot || loc["c1g"] != wsmeta.ArchiveHot {
					t.Fatalf("moved=%d loc=%v, want aborted", moved, loc)
				}
				if !archiveExists(SessionDir(a.dir, "c1")) {
					t.Fatal("rollback lost hot dir")
				}
				return
			}
			if moved != 1 || loc["c1"] != wsmeta.ArchiveArchived {
				t.Fatalf("moved=%d loc=%v, want archived", moved, loc)
			}
		})
	}
}

// T2: an old binary pruning the archived open-parent child's layout placement
// is restored from the shadow; an old binary recreating sessions/<id>/ is a
// conflict that keeps both copies.
func TestArchiveOpenParentChildShadowRestoreAndConflict(t *testing.T) {
	a, rt := openParentArchive(t)
	ctx := context.Background()
	f := rt.facts["worker"]
	f.Busy = true
	rt.facts["worker"] = f
	doc := emptyLayout()
	doc.WorkspaceOrder = []string{rt.project}
	doc.Workspaces[rt.project] = &railLayoutWS{Order: []string{"lead", "c1", "waiting"}, Stars: []string{"c1"}}
	replaceLayoutForTest(t, a.layout, doc)
	archiveCatalogHotForTest(t, a)
	moved, err := a.evictPass(ctx)
	shadowOK(t, err)
	if moved != 1 {
		t.Fatalf("moved=%d", moved)
	}
	rows, err := a.meta.CatalogGet(ctx, []string{"c1"})
	shadowOK(t, err)
	bucket := rows["c1"].BucketDate
	// Old binary prunes the missing hot session from its layout.
	pruned := emptyLayout()
	pruned.WorkspaceOrder = []string{rt.project}
	pruned.Workspaces[rt.project] = &railLayoutWS{Order: []string{"lead", "waiting"}}
	replaceLayoutForTest(t, a.layout, pruned)
	shadowOK(t, restoreArchiveLayout(ctx, a.layout, a.meta))
	w := a.layout.doc.Workspaces[rt.project]
	if w == nil || !slices.Contains(w.Order, "c1") || !slices.Contains(w.Stars, "c1") || slices.Index(w.Order, "c1") > slices.Index(w.Order, "waiting") {
		t.Fatalf("restored layout %+v", w)
	}
	// Old binary recreates the hot directory: conflict, both copies retained.
	shadowOK(t, WriteRegistration(a.dir, Registration{ReplyID: "c1", Project: rt.project, Agent: true, RegisteredAt: a.now().Format(time.RFC3339)}))
	shadowOK(t, a.reconcile(ctx, []string{"c1"}))
	if loc := archiveLocation(t, a, "c1")["c1"]; loc != wsmeta.ArchiveConflict {
		t.Fatalf("location %q, want conflict", loc)
	}
	if !archiveExists(ArchivedSessionDir(a.dir, bucket, "c1")) || !archiveExists(SessionDir(a.dir, "c1")) {
		t.Fatal("conflict lost a copy")
	}
}
