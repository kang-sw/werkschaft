package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"os"
	"sort"
	"time"
)

type archiveFacts struct {
	Session                     Session
	Runtime                     ArchiveRuntimeFacts
	Catalog                     wsmeta.CatalogRow
	Support, Uncertain          bool
	ParentClosed                bool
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
	return row
}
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
			pin(v)
		}
	}
	populateArchiveParentClosed(facts, nil, nil, now)
	for id, f := range facts {
		if t, _ := classifyArchiveTier(f, now); t == 5 {
			pin(id)
		}
	}
	ids := make([]string, 0, len(facts))
	for id := range facts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	seen := map[string]bool{}
	var groups []archiveGroup
	// Tier-3 lead closure is assembled first, so children cannot be split off.
	sort.SliceStable(ids, func(i, j int) bool {
		a, _ := classifyArchiveTier(facts[ids[i]], now)
		b, _ := classifyArchiveTier(facts[ids[j]], now)
		return a == 3 && b != 3
	})
	for _, id := range ids {
		if seen[id] || protected[id] || facts[id].Catalog.Location == wsmeta.ArchiveConflict {
			continue
		}
		f := facts[id]
		tier, _ := classifyArchiveTier(f, now)
		if tier == 4 {
			hasChild := children[id]
			if f.Runtime.MiniReplyID != "" {
				hasChild = true
			}
			if hasChild {
				continue
			}
		}
		if tier < 1 || tier > 4 {
			continue
		}
		members := []string{id}
		if tier == 3 {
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
		g := archiveGroup{ID: id}
		for _, v := range members {
			if seen[v] {
				continue
			}
			q := facts[v]
			if q.Catalog.PromotedAt > 0 {
				q.Catalog.ArchiveActivity = 0
			}
			row := archiveCatalogRow(q, now)
			if row.Tier == 0 {
				row.Tier = tier
			}
			row.GroupID = id
			g.Members = append(g.Members, archiveMember{ID: v, Bucket: row.BucketDate, Row: row, Stamp: q.Session.LastSeen()})
			seen[v] = true
		}

		g.closure = components[id]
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
	active := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, detached := g.detached[id]; !detached {
			active = append(active, id)
		}
	}
	facts, err := a.collectArchiveFacts(ctx, active, false)
	if err != nil {
		return err
	}
	for id, f := range g.detached {
		facts[id] = f
	}
	for _, f := range facts {
		for _, related := range []string{f.Runtime.Parent, f.Runtime.MiniOwnerReplyID, f.Runtime.MiniReplyID} {
			if related != "" && !captured[related] {
				return ErrArchiveBusy
			}
		}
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
		f.ParentClosed = m.Row.Tier == 1
		facts[m.ID] = f
		if tier, _ := classifyArchiveTier(f, a.now()); tier == 5 {
			return ErrArchiveBusy
		}
	}

	// Rebuild protection only within the captured closure. Detached members keep
	// their pre-detach facts; loss of runner ownership is our own mutation.
	allowed := map[string]bool{}
	for _, candidate := range buildArchiveGroups(facts, a.now()) {
		for _, member := range candidate.Members {
			allowed[member.ID] = true
		}
	}
	for _, member := range g.Members {
		if !allowed[member.ID] {
			return ErrArchiveBusy
		}
	}
	return nil
}
