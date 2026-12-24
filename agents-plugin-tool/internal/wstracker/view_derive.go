package wstracker

import (
	"bytes"
	"encoding/json"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsledger"
)

// Derive reads every event the source holds and returns the view state of
// the viewer clone stream ("<member>.<clone>") at now. staleDays <= 0 means
// DefaultStaleDays. A zero now turns stale off.
func Derive(src Source, stream string, now time.Time, staleDays int) *View {
	events, _ := src.Events(wsledger.Cursor{})
	r := replay(events, src.Identity().Genesis, src.Concurrent)
	return r.view(stream, now, staleDays)
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func nz(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// viewCopy detaches a published field from mutable fold/node storage. Refresh
// may update existing nodes while a previous view is being encoded.
func viewCopy[T any](p *T) *T {
	if p == nil {
		return nil
	}
	value := *p
	return &value
}

func ref(n *node) *Ref {
	if n == nil {
		return nil
	}
	return &Ref{ID: n.id, TS: ts(n.ts)}
}

func memberOf(stream string) string {
	for i := 0; i < len(stream); i++ {
		if stream[i] == '.' {
			return stream[:i]
		}
	}
	return stream
}

// itemStatus derives an item's own status from its live assignments, the
// fallback included, so a task always has one (todo in a store with no
// holder to fall back on). A pending rule request holds nothing, so it does
// not make the item pending. idea only when every live holder is at idea:
// it ranks below todo. A dropped assignment is outside the roll-up: the
// item derives from the rest, done when those are all done (a mix of done
// and dropped is done), and dropped only when every live one is dropped.
func (r *replayed) itemStatus(it *item) string {
	if it.kind == "topic" {
		return ""
	}
	var live []*rec
	pending := false
	for _, x := range r.S.recsOn(it.id) {
		switch {
		case x.state == "live":
			live = append(live, x)
		case x.state == "pending" && !x.ruleRequest:
			pending = true
		}
	}
	if len(live) == 0 {
		if pending {
			return "pending"
		}
		return "todo"
	}
	var kept []*rec
	for _, x := range live {
		if x.status != "dropped" {
			kept = append(kept, x)
		}
	}
	if len(kept) == 0 {
		return "dropped"
	}
	all, idea, blocked, review, doing := true, true, false, false, false
	for _, x := range kept {
		all = all && x.status == "done"
		idea = idea && x.status == "idea"
		blocked = blocked || x.status == "blocked"
		review = review || x.status == "in-review"
		doing = doing || x.status == "doing" || x.status == "done"
	}
	switch {
	case all:
		return "done"
	case blocked:
		return "blocked"
	case review:
		return "in-review"
	case doing:
		return "doing"
	case idea:
		return "idea"
	}
	return "todo"
}

// counted: pending assignments are excluded from status and roll-up, so an
// item whose only assignments are pending is not counted; nor is an item
// at idea, nor a dropped one.
func (r *replayed) counted(it *item, st string) bool {
	return it.kind != "topic" && st != "pending" && st != "idea" && st != "dropped"
}

func (r *replayed) view(stream string, now time.Time, staleDays int) *View {
	if staleDays <= 0 {
		staleDays = DefaultStaleDays
	}
	S := r.S
	v := memberOf(stream)
	me := S.members[v]
	isMember := S.liveMember(v)
	R := reachMap(S.reach(v, 99))
	children := S.children()
	nowStr := ""
	if !now.IsZero() {
		nowStr = ts(now)
	}
	vw := &View{Now: nowStr, Heads: map[string]int{}, RolesProblems: rolesProblems(r.g.raw)}
	for k, q := range r.heads {
		vw.Heads[k] = q
	}

	// events
	for _, n := range r.nodes {
		e := EventView{ID: n.id, Alias: n.alias, Stream: n.stream, Member: n.member, Seq: n.seq, TS: ts(n.ts),
			Type: n.typ, Origin: n.origin, Payload: bytes.Clone(n.ev.Payload), Status: n.status, Reason: nz(n.reason),
			Ignored: n.ignored, Markers: []Marker{}, Superseded: []Superseded{}, Thread: nz(n.thread),
			ParentThread: nz(n.parentThread)}
		if len(e.Payload) == 0 || string(e.Payload) == "null" {
			e.Payload = json.RawMessage("{}")
		}
		for _, m := range n.markers {
			mk := Marker{Kind: m.kind, Field: m.field, Other: m.other, Winner: m.winner, Mine: nz(m.mine), Theirs: nz(m.theirs)}
			if o := r.byID[m.other]; o != nil {
				mk.OtherMember = viewCopy(&o.member)
			}
			e.Markers = append(e.Markers, mk)
		}
		for _, x := range n.superseded {
			e.Superseded = append(e.Superseded, Superseded{Field: x.field, By: x.by, Why: x.why})
		}
		vw.Events = append(vw.Events, e)
	}

	// assignments
	vw.Assignments = map[string]Assignment{}
	var A []*Assignment
	for _, x := range S.recs {
		if x.fallback && x.state != "live" {
			continue // an ended fallback period holds nothing worth showing
		}
		last := x.ts
		if x.last != nil {
			last = x.last.ts
		}
		a := Assignment{ID: x.id, Item: x.item, To: x.to, By: x.by, Sender: x.sender, Completion: x.completion,
			State: x.state, Forced: x.forced, Status: x.status, Note: nz(x.note), NoteBy: nz(x.noteBy), Via: x.via,
			TS: ts(x.ts), Inherited: x.inherited != "", HandoffOf: nz(x.handoffOf), HandoffNote: nz(x.handoffNote),
			AnswerNote: nz(x.answerNote), Restored: ref(x.restored), Restores: nz(x.restores), Accepted: ref(x.accepted),
			LeadAtAccept: nz(x.leadAtAccept), StatusBy: nz(x.noteBy), LastUpdate: ts(last), lastUpdate: last, Fallback: x.fallback}
		if ru := S.ruleByID[x.rule]; ru != nil {
			a.Rule, a.RuleRequest, a.RuleLevels = viewCopy(&ru.id), x.ruleRequest, ruleLevels(ru)
		}
		if q := S.asg[x.handoffOf]; x.handoffOf != "" && q != nil {
			a.HandoffFrom = viewCopy(&q.to)
		}
		if x.ended != nil {
			a.Ended = &Ended{ID: x.ended.id, Type: x.ended.typ, TS: ts(x.ended.ts), By: x.ended.member}
		}
		if x.to == x.by {
			zero := 0
			a.Depth = &zero
		} else if d, ok := reachMap(S.reach(x.by, 99))[x.to]; ok {
			a.Depth = &d
		}
		if x.last != nil {
			for _, w := range x.writes {
				if w == x.last {
					a.StatusOrigin = viewCopy(&x.last.origin)
					break
				}
			}
		}
		a.Stale = x.state == "live" && !now.IsZero() && (x.status == "doing" || x.status == "blocked") &&
			now.Sub(last).Hours()/24 >= float64(staleDays)
		vw.Assignments[x.id] = a
		A = append(A, &a)
	}

	// items
	lastAct := map[string]time.Time{}
	threads := map[string][]string{}
	for _, n := range r.nodes {
		if n.status == "applied" && n.thread != "" && n.ts.After(lastAct[n.thread]) {
			lastAct[n.thread] = n.ts
		}
		for _, t := range []string{n.thread, n.parentThread} {
			if t != "" {
				threads[t] = append(threads[t], n.id)
			}
		}
	}
	// (528) Sibling order: each placement (a create, or a move the item's
	// position register shows), in fold order, goes right after its after
	// anchor, first for "", last when the field is absent (every item
	// created before it existed) or the anchor is not a sibling placed so
	// far. A hidden anchor keeps its place, so hiding a row moves no other
	// row; a moved item leaves a vacated slot behind, so a row anchored on it
	// stays where it was, and an anchor found only as vacated slots takes the
	// last of them. Concurrent inserts after one anchor: the later in fold
	// order lands nearer the anchor.
	type slot struct {
		id   string
		gone bool
	}
	slots := map[string][]slot{}
	where := map[string]string{}
	for _, pl := range S.place {
		if old, ok := where[pl.id]; ok {
			for i := range slots[old] {
				if x := &slots[old][i]; x.id == pl.id && !x.gone {
					x.gone = true
					break
				}
			}
		}
		key := ""
		if pl.parent != "" && S.items[pl.parent] != nil {
			key = pl.parent
		}
		l, at := slots[key], -1
		if pl.afterSet && pl.after != "" {
			for i, x := range l {
				if x.id == pl.after {
					at = i
					if !x.gone {
						break
					}
				}
			}
		}
		x := slot{id: pl.id}
		switch {
		case pl.afterSet && pl.after == "":
			l = append([]slot{x}, l...)
		case at < 0:
			l = append(l, x)
		default:
			l = append(l[:at+1], append([]slot{x}, l[at+1:]...)...)
		}
		slots[key] = l
		where[pl.id] = key
	}
	sib := map[string][]string{}
	for key, l := range slots {
		for _, x := range l {
			if !x.gone {
				sib[key] = append(sib[key], x.id)
			}
		}
	}
	// (531) Backlinks: the shown items, then the shown comments on shown
	// items, that reference an item, each once, in fold order; an item's own
	// thread excluded.
	backrefs := map[string][]string{}
	backref := func(t, from string) {
		if !contains(backrefs[t], from) {
			backrefs[t] = append(backrefs[t], from)
		}
	}
	for _, id := range S.iorder {
		if it := S.items[id]; !it.hidden {
			for _, t := range it.refs {
				if t != id && S.items[t] != nil {
					backref(t, id)
				}
			}
		}
	}
	for _, id := range S.corder {
		q := S.comments[id]
		if host := S.items[q.item]; !q.hidden && host != nil && !host.hidden {
			for _, t := range q.refs {
				if t != q.item && S.items[t] != nil {
					backref(t, id)
				}
			}
		}
	}

	vw.Items = map[string]ItemView{}
	status := map[string]string{}
	visibleChildren := map[string][]*item{}
	for _, id := range S.iorder {
		it := S.items[id]
		status[id] = r.itemStatus(it)
		if !it.hidden {
			visibleChildren[it.parent] = append(visibleChildren[it.parent], it)
		}
	}
	subtasks := func(id string) []*item {
		return visibleChildren[id]
	}
	for _, id := range S.iorder {
		it := S.items[id]
		var chain []string
		for cur, d := it, 0; cur != nil && d < 50; d++ {
			chain = append(chain, cur.author)
			if cur.parent == "" {
				break
			}
			cur = S.items[cur.parent]
		}
		var started *time.Time
		var recIDs, pend []string
		for _, x := range S.recsOn(id) {
			if !x.fallback || x.state == "live" {
				recIDs = append(recIDs, x.id)
			}
			if x.state == "pending" {
				pend = append(pend, x.id)
			}
			for _, w := range x.writes {
				if w.typ == TypeItemStatus && w.p.str("status") == "doing" && (started == nil || w.ts.Before(*started)) {
					t := w.ts
					started = &t
				}
			}
		}
		lv := S.prio.level(it.priority)
		iv := ItemView{ID: id, Alias: it.alias, Kind: it.kind, Title: it.title, Body: it.body, BodyRev: S.bodyRev(id), Project: it.project, Labels: S.liveLabels(it.labels),
			Due: viewCopy(it.due), Start: viewCopy(it.start), Priority: it.priority, PriorityLevel: lv, PriorityName: S.prio.names[lv], Author: it.author,
			TS: ts(it.ts), Hidden: it.hidden, Edited: ref(it.edited), Status: nz(status[id]),
			CanUnhide: it.hidden && isMember && S.canSetItemHidden(it, v) && !S.itemParentHidden(it),
			Counted:   r.counted(it, status[id]), Children: []string{}, Assignments: orEmpty(recIDs), Pending: orEmpty(pend),
			Thread: orEmpty(threads[id]), Depth: len(chain) - 1,
			Mentions: append([]string{}, it.mentions...), Attachments: attachmentViews(it.attachments),
			Refs: append([]string{}, it.refs...), Backrefs: orEmpty(backrefs[id]), Requests: []string{}, CC: []string{},
			CCSources: map[string]CCSourceView{}, OrgCC: []OrgCCView{}}
		for _, e := range it.cc {
			if S.liveMember(e.member) {
				iv.CC = append(iv.CC, e.member)
				sources := CCSourceView{Personal: e.personal, Orgs: []string{}}
				for _, oid := range S.oorder {
					if e.orgs[oid] {
						sources.Orgs = append(sources.Orgs, oid)
					}
				}
				iv.CCSources[e.member] = sources
			}
		}
		if len(it.ccExcluded) > 0 {
			for member, excluded := range it.ccExcluded {
				if excluded && S.liveMember(member) {
					iv.CCExcluded = append(iv.CCExcluded, member)
				}
			}
			sort.Strings(iv.CCExcluded)
		}
		for _, reg := range S.ccOrgsByItem[id] {
			if !reg.active {
				continue
			}
			entry := OrgCCView{Org: reg.org, Added: []string{}}
			for _, member := range S.morder {
				if reg.added[member] {
					entry.Added = append(entry.Added, member)
				}
			}
			iv.OrgCC = append(iv.OrgCC, entry)
		}
		if o := S.activeOpen(it); o != nil {
			iv.Open = &OpenView{ID: o.node.id, By: o.by, Scope: o.scope, TS: ts(o.node.ts)}
			iv.Claimable = !it.hidden && S.liveFallback(id).to != v && S.inScope(o, v)
		}
		for _, rid := range S.rorder {
			if S.reqs[rid].item == id {
				iv.Requests = append(iv.Requests, rid)
			}
		}
		if it.parent != "" && S.items[it.parent] != nil {
			iv.Parent = viewCopy(&it.parent)
		}
		iv.LastActivity = ts(it.ts)
		if t, ok := lastAct[id]; ok {
			iv.LastActivity = ts(t)
		}
		if started != nil {
			s := ts(*started)
			iv.Started = &s
		}
		iv.Children = append(iv.Children, sib[id]...)
		// roll-up
		iv.Rollup = Rollup{Counts: map[string]int{}, Blocked: []string{}}
		for _, k := range subtasks(id) {
			if r.counted(k, status[k.id]) {
				iv.Rollup.Total++
				iv.Rollup.Counts[status[k.id]]++
			}
		}
		var walk func(id string, depth int)
		walk = func(id string, depth int) {
			if depth > 30 {
				return
			}
			for _, k := range subtasks(id) {
				if r.counted(k, status[k.id]) && status[k.id] == "blocked" {
					iv.Rollup.Blocked = append(iv.Rollup.Blocked, k.id)
				}
				walk(k.id, depth+1)
			}
		}
		walk(id, 0)
		for _, t := range iv.Thread {
			if len(r.byID[t].markers) > 0 {
				iv.Concurrent++
			}
		}
		for i := len(chain) - 1; i >= 0; i-- {
			iv.Chain = append(iv.Chain, chain[i])
		}
		vw.Items[id] = iv
	}
	vw.ItemOrder = []string{}
	var walkOrder func(parent string)
	walkOrder = func(parent string) {
		for _, id := range sib[parent] {
			vw.ItemOrder = append(vw.ItemOrder, id)
			walkOrder(id)
		}
	}
	walkOrder("")

	vw.Requests = map[string]RequestView{}
	for _, rid := range S.rorder {
		q := S.reqs[rid]
		rv := RequestView{ID: rid, Item: q.item, By: q.by, Assignee: q.holder, Assignment: nz(q.of), State: q.state,
			Note: nz(q.note), AnswerNote: nz(q.answerNote), TS: ts(q.node.ts)}
		if q.ended != nil {
			rv.Ended = &Ended{ID: q.ended.id, Type: q.ended.typ, TS: ts(q.ended.ts), By: q.ended.member}
		}
		vw.Requests[rid] = rv
	}

	vw.Rules = map[string]RuleView{}
	for _, ru := range S.rules {
		rv := RuleView{ID: ru.id, Item: ru.item, Via: ru.via, By: ru.by, Root: ru.root, AssignRoot: ru.assignRoot, Org: nz(ru.org), IncludeRoot: ru.includeRoot,
			Levels: ruleLevels(ru), Completion: ru.completion, State: ru.state, Request: nz(ru.request), Ended: nz(ru.ended), TS: ts(ru.ts)}
		if ru.ended != "" {
			rv.State = "ended"
		}
		vw.Rules[ru.id] = rv
	}

	vw.Comments = map[string]CommentView{}
	for _, id := range S.corder {
		q := S.comments[id]
		cv := CommentView{ID: id, Item: q.item, Author: q.author, Body: q.body, ReplyTo: nz(q.replyTo), TS: ts(q.ts),
			Edited: ref(q.edited), Mentions: append([]string{}, q.mentions...), Attachments: attachmentViews(q.attachments),
			Refs: append([]string{}, q.refs...)}
		if q.hiddenBy != nil {
			cv.Hidden = viewCopy(&q.hiddenBy.id)
			cv.CanUnhide = isMember && q.author == v
		}
		vw.Comments[id] = cv
	}

	vw.Members = map[string]MemberView{}
	for _, id := range S.morder {
		m := S.members[id]
		mv := MemberView{ID: id, Name: m.profile.DisplayName(), Profile: m.profile, Avatar: m.profile.Avatar(), Leads: orEmpty(append([]string(nil), m.leads...)), Keys: []string{},
			Revoked: []RevokedKey{}, Admin: S.admins[id], Children: orEmpty(append([]string(nil), children[id]...))}
		for _, k := range m.keys {
			mv.Keys = append(mv.Keys, k.text)
		}
		for _, k := range m.revoked {
			mv.Revoked = append(mv.Revoked, RevokedKey{Key: k.key.text, By: k.by.id})
		}
		if m.removed != nil {
			mv.Removed = viewCopy(&m.removed.id)
		}
		if m.joined != nil {
			mv.Joined = viewCopy(&m.joined.id)
		}
		if d, ok := R[id]; ok {
			mv.Depth = &d
		}
		switch {
		case len(m.leads) == 0:
			mv.Role = "root"
		case len(children[id]) > 0:
			mv.Role = "lead"
		default:
			mv.Role = "member"
		}
		vw.Members[id] = mv
	}

	vw.Viewer = Viewer{Member: v, Stream: stream, Name: v, Admin: S.admins[v], Followers: orEmpty(append([]string(nil), children[v]...)),
		Reach: R, IsMember: isMember}
	if me != nil {
		vw.Viewer.Name = me.profile.DisplayName()
		pr := me.profile
		vw.Viewer.Profile = &pr
		vw.Viewer.Lead = nz(me.lead())
	}
	vw.Priority = PriorityLevels{Names: append([]string(nil), S.prio.names...), Default: S.prio.def}
	vw.Attachments = AttachmentLimit{MaxBytes: S.attMax}
	vw.Labels = []LabelView{}
	for _, id := range S.lorder {
		if l := S.liveLabel(id); l != nil {
			vw.Labels = append(vw.Labels, LabelView{ID: id, Name: l.name, Color: l.color})
		}
	}
	vw.Orgs = []OrgView{}
	for _, id := range S.oorder {
		o := S.orgs[id]
		ov := OrgView{ID: id, Name: o.name, Head: o.head}
		if o.removed != nil {
			ov.Removed = viewCopy(&o.removed.id)
		}
		vw.Orgs = append(vw.Orgs, ov)
	}
	vw.Admins = append([]string{}, S.aorder...)

	r.viewerLists(vw, A, v, children)

	vw.Stats = Stats{Events: len(vw.Events)}
	for _, e := range vw.Events {
		if e.Status != "applied" {
			vw.Stats.Flagged++
		}
		if len(e.Markers) > 0 {
			vw.Stats.Concurrent++
		}
	}
	return vw
}

// ruleLevels is a rule's levels for the view: nil for the whole subtree.
func ruleLevels(ru *rule) *float64 {
	if ru.levels == 0 {
		return nil
	}
	l := ru.levels
	return &l
}

func attachmentViews(l []attachment) []AttachmentView {
	out := make([]AttachmentView, len(l))
	for i, a := range l {
		out[i] = AttachmentView{OID: a.oid, Name: a.name, Size: a.size, Mime: a.mime}
	}
	return out
}

func orEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}
