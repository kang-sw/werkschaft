package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"os"
	"sort"
	"sync/atomic"
	"time"
)

type archiveFacts struct {
	Session                     Session
	Runtime                     ArchiveRuntimeFacts
	Catalog                     wsmeta.CatalogRow
	Support, Uncertain          bool
	ParentClosed                bool
	MiniOwned                   bool // another session's runtime names this one as its mini-assistant
	AdmittedAt                  time.Time
	DirMtime, ToolAt, MessageAt time.Time
}

func archiveEnded(f archiveFacts, now time.Time) bool {
	return f.Session.EndedAt != "" || f.Runtime.Closed || f.Runtime.Retired || (!f.Session.Hosted && !f.Session.Agent && !f.Session.Registration.Live(now))
}
func classifyArchiveTier(f archiveFacts, now time.Time) (int, string) {
	s, r := f.Session, f.Runtime
	ended := archiveEnded(f, now)
	if f.Uncertain || ((s.Hosted || s.Agent) && !r.Known) {
		return 5, "uncertain"
	}
	// CronUnverified deliberately stays eligible: the per-group detach is
	// authoritative and refusals back off without repeated bulk inbox reads.
	if f.Support || r.CompanionRole != "" || r.Resident || r.ExecLive > 0 || r.CronHeld || r.CronScheduled || r.TurnOpen || r.Busy || s.Registration.Live(now) {
		return 5, "running or protected"
	}
	if !ended && (s.HostPID != 0 || s.OpenAskIDs != "" || s.OpenAckIDs != "" || s.CountPolicy > 0 || s.CountUnheldAcks > 0 || r.UnreadMail > 0 || r.PendingReports > 0) {
		return 5, "pending input"
	}
	if !f.AdmittedAt.IsZero() && now.Sub(f.AdmittedAt) < 24*time.Hour {
		return 5, "writer admission cooldown"
	}
	if f.Catalog.PromotedAt > 0 && now.Sub(time.UnixMilli(f.Catalog.PromotedAt)) < 24*time.Hour {
		return 5, "promotion cooldown"
	}
	if r.Parent != "" || (s.Agent && !r.Lead) {
		if ended && f.ParentClosed {
			return 1, "closed child"
		}
		// Parked children only move as part of a dormant lead's closure.
		if r.Parked {
			return 0, "parked child"
		}
		// (3789)=a: a closed subagent or dead-binding (handed-off) worker of an
		// open parent detaches on its own. Unlike (3729)=b, static pins block;
		// a mini-assistant stays in its open lead's closure.
		if (r.Closed || r.Retired) && r.MiniOwnerReplyID == "" && !f.MiniOwned {
			if archiveStaticPinned(f) {
				return 5, "pending input"
			}
			return 1, "closed child of open lead"
		}
		return 5, "open child"
	}
	if ended {
		return 2, "ended"
	}
	if !r.Lead {
		return 5, "unknown lead"
	}
	if s.Hidden && (r.Parked || s.HostStopped) {
		return 3, "hidden dormant lead"
	}
	at, _ := archiveClock(f, now)
	if s.Lifecycle == SessionStopped || ((r.Parked || s.Lifecycle == SessionAsleep) && !at.IsZero() && now.Sub(at) >= 24*time.Hour) {
		return 4, "dormant lead"
	}
	return 5, "active lead"
}

// archiveStaticPinned reports the (3789)=a open-parent static pins that the
// closed-parent exemption ignores. Exec, cron and runtime holds are hard pins
// above; ring pins are checked at move time by recheckGroup.
func archiveStaticPinned(f archiveFacts) bool {
	s, r := f.Session, f.Runtime
	return s.OpenAskIDs != "" || s.OpenAckIDs != "" || s.CountPolicy > 0 || s.CountUnheldAcks > 0 || r.UnreadMail > 0 || r.PendingReports > 0
}

// Only cached activity participates. Never open transcript/ring stores here;
// LastSeen is deliberately reserved for expiry and registration freshness.
func archiveClock(f archiveFacts, now time.Time) (time.Time, string) {
	valid := func(t time.Time) bool { return !t.IsZero() && !t.After(now.Add(24*time.Hour)) }
	activity := time.Time{}
	for _, t := range []time.Time{f.ToolAt, f.MessageAt, f.Runtime.LastActiveAt} {
		if valid(t) && t.After(activity) {
			activity = t
		}
	}
	if valid(activity) {
		return activity, "activity"
	}
	for _, v := range []struct {
		t time.Time
		s string
	}{{parseArchiveTime(f.Session.HostStoppedAt), "host_stopped"}, {parseArchiveTime(f.Session.RegisteredAt), "registered"}, {f.Runtime.LastActiveAt, "last_active"}, {f.Runtime.CreatedAt, "created"}, {f.DirMtime, "dir_mtime"}} {
		if valid(v.t) {
			return v.t, v.s
		}
	}
	return time.Time{}, ""
}
func parseArchiveTime(s string) time.Time { t, _ := time.Parse(time.RFC3339Nano, s); return t }
func archiveExpiry(f archiveFacts, now time.Time) (string, time.Time) {
	s, r := f.Session, f.Runtime
	if f.Uncertain || f.Support || r.CompanionRole != "" || retainsPiHistory(s.Harness) {
		return "", time.Time{}
	}
	class := ""
	if !s.Hosted && !s.Agent && !s.Registration.Live(now) {
		class = "ended_cli"
	} else if r.Known && archiveEnded(f, now) {
		if r.Lead && s.Hosted {
			class = "retired_lead"
		} else if r.Parent != "" || s.Agent {
			class = "closed_subagent"
		}
	}
	if class == "" {
		return "", time.Time{}
	}
	basis := s.LastSeen()
	if basis.IsZero() {
		basis = r.EndedAt
	}
	if basis.IsZero() {
		basis = f.DirMtime
	}
	return class, basis
}
func archiveCatalogRow(f archiveFacts, now time.Time) wsmeta.CatalogRow {
	row := f.Catalog
	row.ReplyID = f.Session.ReplyID
	if row.ArchiveActivity == 0 {
		at, source := archiveClock(f, now)
		if !at.IsZero() {
			row.ArchiveActivity = at.UnixMilli()
			row.BucketDate = at.UTC().Format("20060102")
			row.DateSource = source
		}
	}
	row.Tier, _ = classifyArchiveTier(f, now)
	row.ExpiryClass = ""
	row.ExpiryBasisAt = 0
	cl, at := archiveExpiry(f, now)
	row.ExpiryClass = cl
	if !at.IsZero() {
		row.ExpiryBasisAt = at.UnixMilli()
	}
	row.UnreadMail = f.Runtime.UnreadMail
	row.OpenAsks = f.Session.CountPolicy
	row.OpenAcks = f.Session.CountUnheldAcks
	row.RowJSON, _ = json.Marshal(f.Session)
	archiveRowMarshals.Add(1)
	return row
}

// archiveRowMarshals counts row-body serializations; only archival builds them.
var archiveRowMarshals atomic.Int64

func archiveParentOwner(id string, f archiveFacts, reverseMini map[string]string) string {
	owner := f.Runtime.Parent
	if owner == "" {
		owner = f.Runtime.MiniOwnerReplyID
	}
	if owner == "" {
		owner = reverseMini[id]
	}
	return owner
}

// populateArchiveParentClosed resolves ParentClosed from in-memory facts, then
// the hot index (for bounded batches in migrateStep), and finally archived
// catalog rows when the parent has already been evicted.
func populateArchiveParentClosed(facts map[string]archiveFacts, idx *Index, archived map[string]wsmeta.CatalogRow, now time.Time) {
	reverseMini := map[string]string{}
	for id, f := range facts {
		if f.Runtime.MiniReplyID != "" {
			reverseMini[f.Runtime.MiniReplyID] = id
		}
	}
	for id, f := range facts {
		if reverseMini[id] != "" && !f.MiniOwned {
			f.MiniOwned = true // partial fact maps never clear it
			facts[id] = f
		}
		owner := archiveParentOwner(id, f, reverseMini)
		if owner == "" {
			continue
		}
		if p, ok := facts[owner]; ok {
			f.ParentClosed = archiveEnded(p, now) || p.Session.Hidden || p.Catalog.Location == wsmeta.ArchiveArchived
			facts[id] = f
			continue
		}
		if idx != nil {
			if p, ok := idx.PeekSession(owner); ok {
				f.ParentClosed = p.EndedAt != "" || p.Hidden
				facts[id] = f
				continue
			}
		}
		if p, ok := archived[owner]; ok && p.Location == wsmeta.ArchiveArchived {
			f.ParentClosed = true
			facts[id] = f
		}
	}
}

func (a *sessionArchive) populateParentClosed(ctx context.Context, facts map[string]archiveFacts) error {
	var missing []string
	if a != nil && a.meta != nil {
		reverseMini := map[string]string{}
		for id, f := range facts {
			if f.Runtime.MiniReplyID != "" {
				reverseMini[f.Runtime.MiniReplyID] = id
			}
		}
		seen := map[string]bool{}
		for id, f := range facts {
			owner := archiveParentOwner(id, f, reverseMini)
			if owner == "" || seen[owner] || !ValidReplyID(owner) {
				continue
			}
			if _, ok := facts[owner]; ok {
				continue
			}
			if a.idx != nil {
				if _, ok := a.idx.PeekSession(owner); ok {
					continue
				}
			}
			seen[owner] = true
			missing = append(missing, owner)
		}
	}
	var archived map[string]wsmeta.CatalogRow
	if len(missing) > 0 {
		var err error
		archived, err = a.meta.CatalogGet(ctx, missing)
		if err != nil {
			return err
		}
	}
	var idx *Index
	now := time.Now()
	if a != nil {
		idx = a.idx
		now = a.now()
	}
	populateArchiveParentClosed(facts, idx, archived, now)
	return nil
}

func buildArchiveGroups(facts map[string]archiveFacts, now time.Time) []archiveGroup {
	return buildArchiveGroupsFor(facts, now, "")
}

// buildArchiveGroupsFor assembles ladder groups over facts. A non-empty target
// materializes (and serializes) only the group containing target; every other
// group is still assembled so membership matches the full build.
func buildArchiveGroupsFor(facts map[string]archiveFacts, now time.Time, target string) []archiveGroup {
	return buildArchiveGroupsMode(facts, now, target, nil)
}

// archiveGroupMembership reports which IDs a full build would group, without
// serializing any row body (lane rechecks need membership only).
func archiveGroupMembership(facts map[string]archiveFacts, now time.Time) map[string]bool {
	members := map[string]bool{}
	buildArchiveGroupsMode(facts, now, "", members)
	return members
}

func buildArchiveGroupsMode(facts map[string]archiveFacts, now time.Time, target string, membership map[string]bool) []archiveGroup {
	edges := map[string][]string{}
	link := func(a, b string) {
		if a != "" && b != "" {
			edges[a] = append(edges[a], b)
			edges[b] = append(edges[b], a)
		}
	}
	children := map[string]bool{}
	for id, f := range facts {
		if f.Runtime.Parent != "" {
			children[f.Runtime.Parent] = true
		}
		if f.Runtime.MiniOwnerReplyID != "" {
			children[f.Runtime.MiniOwnerReplyID] = true
		}
		link(id, f.Runtime.Parent)
		link(id, f.Runtime.MiniOwnerReplyID)
		link(id, f.Runtime.MiniReplyID)
	}
	populateArchiveParentClosed(facts, nil, nil, now)
	reverseMini := map[string]string{}
	for id, f := range facts {
		if f.Runtime.MiniReplyID != "" {
			reverseMini[f.Runtime.MiniReplyID] = id
		}
	}
	tiers := make(map[string]int, len(facts))
	owner := map[string]string{}
	detachable := map[string]bool{}
	for id, f := range facts {
		tiers[id], _ = classifyArchiveTier(f, now)
		owner[id] = archiveParentOwner(id, f, reverseMini)
		// (3789)=a: an open parent's tier-5 pin does not spread down to this child.
		detachable[id] = tiers[id] == 1 && !f.ParentClosed
	}

	// Every member shares its component slice, including ended child-only groups.
	// Building a closure separately for each sibling would be quadratic.
	components := map[string][]string{}
	for id := range facts {
		if _, ok := components[id]; ok {
			continue
		}
		seen := map[string]bool{}
		var component []string
		var visit func(string)
		visit = func(n string) {
			if seen[n] {
				return
			}
			seen[n] = true
			if _, ok := facts[n]; !ok {
				return
			}
			component = append(component, n)
			for _, v := range edges[n] {
				visit(v)
			}
		}
		visit(id)
		for _, n := range component {
			components[n] = component
		}
	}
	protected := map[string]bool{}
	var pin func(string)
	pin = func(id string) {
		if protected[id] {
			return
		}
		protected[id] = true
		for _, v := range edges[id] {
			// A pin spreads upward from a live descendant through the child to all
			// of its ancestors, but never from the open parent down to the child.
			if detachable[v] && owner[v] == id {
				continue
			}
			pin(v)
		}
	}
	for id, t := range tiers {
		if t == 5 {
			pin(id)
		}
	}
	// Parking alone never proves cold eligibility: a parked (Tier 0) or
	// otherwise non-ended descendant of a (3789)=a detachable child pins it like
	// a live descendant. Parked children still move inside a dormant lead's
	// closure, which is not a detachable subtree.
	for id, ok := range detachable {
		if !ok || protected[id] {
			continue
		}
		for _, v := range archiveSubtree(id, owner[id], edges, facts)[1:] {
			if tiers[v] == 0 || !archiveEnded(facts[v], now) {
				pin(v)
			}
		}
	}
	ids := make([]string, 0, len(facts))
	for id := range facts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	var groups []archiveGroup
	// Tier-3 lead closure is assembled first, then (3789)=a detached subtrees,
	// so children cannot be split off either.
	rank := func(id string) int {
		switch {
		case tiers[id] == 3:
			return 0
		case detachable[id]:
			return 1
		}
		return 2
	}
	sort.SliceStable(ids, func(i, j int) bool { return rank(ids[i]) < rank(ids[j]) })
	for _, id := range ids {
		if seen[id] || protected[id] || facts[id].Catalog.Location == wsmeta.ArchiveConflict {
			continue
		}
		f := facts[id]
		tier := tiers[id]
		if tier == 4 && (children[id] || f.Runtime.MiniReplyID != "") {
			continue
		}
		if tier < 1 || tier > 4 {
			continue
		}
		members := []string{id}
		var subtree []string
		if detachable[id] {
			// An unprotected detached child has no pinned descendant or mini (a
			// pin spreads up to it), so its whole subtree moves with it.
			subtree = archiveSubtree(id, owner[id], edges, facts)
			members = subtree
		} else if tier == 3 {
			var visit func(string)
			walked := map[string]bool{id: true}
			visit = func(n string) {
				for _, v := range edges[n] {
					if walked[v] {
						continue
					}
					walked[v] = true
					if _, ok := facts[v]; ok {
						members = append(members, v)
						visit(v)
					}
				}
			}
			visit(id)
		}
		materialize := target == "" && membership == nil
		if membership != nil {
			for _, v := range members {
				if !seen[v] {
					membership[v] = true
				}
			}
		} else if !materialize {
			for _, v := range members {
				if v == target && !seen[v] {
					materialize = true
				}
			}
		}
		g := archiveGroup{ID: id}
		for _, v := range members {
			if seen[v] {
				continue
			}
			seen[v] = true
			if !materialize {
				continue
			}
			q := facts[v]
			// (3719) hot rows track their activity clock until archival; only a
			// migration-keyed pending-hot row keeps its frozen key (3792-r4).
			if q.Catalog.PromotedAt > 0 || q.Catalog.Location != wsmeta.ArchivePendingHot {
				q.Catalog.ArchiveActivity = 0
			}
			row := archiveCatalogRow(q, now)
			if row.Tier == 0 {
				row.Tier = tier
			}
			row.GroupID = id
			g.Members = append(g.Members, archiveMember{ID: v, Bucket: row.BucketDate, Row: row, Stamp: q.Session.LastSeen()})
		}
		if !materialize || len(g.Members) == 0 {
			continue
		}
		if detachable[id] {
			g.closure = subtree
			g.parentLink = owner[id]
		} else {
			g.closure = components[id]
		}
		groups = append(groups, g)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i].Members[0].Row, groups[j].Members[0].Row
		if a.Tier != b.Tier {
			return a.Tier < b.Tier
		}
		if a.ArchiveActivity != b.ArchiveActivity {
			return a.ArchiveActivity < b.ArchiveActivity
		}
		return groups[i].ID < groups[j].ID
	})
	return groups
}

// archiveSubtree is id's descendant and mini closure without the edge to its
// owner: sibling spawns elsewhere in an open lead's tree are not captured.
func archiveSubtree(id, owner string, edges map[string][]string, facts map[string]archiveFacts) []string {
	seen := map[string]bool{id: true, owner: true}
	out := []string{id}
	for i := 0; i < len(out); i++ {
		for _, v := range edges[out[i]] {
			if seen[v] {
				continue
			}
			seen[v] = true
			if _, ok := facts[v]; ok {
				out = append(out, v)
			}
		}
	}
	return out
}

func (a *sessionArchive) recheckLadder(ctx context.Context, g archiveGroup, runtime map[string]ArchiveRuntimeFacts) error {
	if err := a.recheckGroup(ctx, g, runtime); err != nil {
		return err
	}

	ids := g.closure
	if len(ids) == 0 {
		for _, m := range g.Members {
			ids = append(ids, m.ID)
		}
	}
	captured := map[string]bool{}
	for _, id := range ids {
		captured[id] = true
	}
	parent := g.parentLink
	if parent != "" && captured[parent] {
		parent = ""
	}
	if parent != "" {
		captured[parent] = true
	}
	// Only the captured closure's own links are rediscovered: the open parent's
	// other children are outside a (3789)=a subtree closure.
	if discovery, ok := a.rt.(SessionArchiveRelations); ok {
		for _, id := range discovery.ArchiveRelatedIDs(ids) {
			if !captured[id] {
				return ErrArchiveBusy
			}
		}
	}

	// A detached member may have been explicitly adopted again since our move.
	// Unknown is expected after detach; fresh ownership is an external revival.
	if a.rt != nil && len(g.detached) > 0 {
		detachedIDs := make([]string, 0, len(g.detached))
		for id := range g.detached {
			detachedIDs = append(detachedIDs, id)
		}
		for _, fresh := range a.rt.ArchiveFacts(detachedIDs) {
			if fresh.Known || fresh.Resident || fresh.Busy || fresh.ExecLive > 0 || fresh.CronHeld || fresh.CronScheduled || fresh.TurnOpen {
				return ErrArchiveBusy
			}
		}
	}
	active := make([]string, 0, len(ids)+1)
	for _, id := range ids {
		if _, detached := g.detached[id]; !detached {
			active = append(active, id)
		}
	}
	if parent != "" && a.idx != nil {
		if _, hot := a.idx.PeekSession(parent); hot {
			active = append(active, parent)
		}
	}
	facts, err := a.collectArchiveFacts(ctx, active, false)
	if err != nil {
		return err
	}
	for id, f := range g.detached {
		facts[id] = f
	}
	for _, m := range g.Members {
		f := facts[m.ID]
		reg, err := ReadRegistrationFresh(a.dir, m.ID)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		f.Session.Registration = reg
		f.Session.ReplyID = m.ID
		f.Runtime = runtime[m.ID]
		f.ParentClosed = false
		facts[m.ID] = f
	}
	// Re-derive every parent state under the lane (hot facts, hot index, then
	// archived catalog), so an open parent never gets the (3729)=b exemption.
	if err := a.populateParentClosed(ctx, facts); err != nil {
		return err
	}
	if parent != "" {
		delete(facts, parent)
	}
	for _, f := range facts {
		for _, related := range []string{f.Runtime.Parent, f.Runtime.MiniOwnerReplyID, f.Runtime.MiniReplyID} {
			if related != "" && !captured[related] {
				return ErrArchiveBusy
			}
		}
	}
	for _, m := range g.Members {
		if tier, _ := classifyArchiveTier(facts[m.ID], a.now()); tier == 5 {
			return ErrArchiveBusy
		}
	}

	// Rebuild protection only within the captured closure. Detached members keep
	// their pre-detach facts; loss of runner ownership is our own mutation.
	allowed := archiveGroupMembership(facts, a.now())
	for _, member := range g.Members {
		if !allowed[member.ID] {
			return ErrArchiveBusy
		}
	}
	return nil
}
