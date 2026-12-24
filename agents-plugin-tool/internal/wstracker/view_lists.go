package wstracker

import (
	"sort"
	"time"
)

// teamLoad are the statuses a team row's Load counts (613 a): the work in
// the member's hands; idea, in-review (waiting on a reviewer), done, and
// dropped are not.
var teamLoad = map[string]bool{"todo": true, "doing": true, "blocked": true}

var rank = map[string]int{"blocked": 0, "doing": 1, "todo": 2, "idea": 3, "in-review": 4, "done": 5, "dropped": 6}

func ids(l []*Assignment) []string {
	out := make([]string, len(l))
	for i, a := range l {
		out[i] = a.ID
	}
	return out
}

func filter(l []*Assignment, f func(*Assignment) bool) []*Assignment {
	var out []*Assignment
	for _, a := range l {
		if f(a) {
			out = append(out, a)
		}
	}
	return out
}

// viewerLists fills the viewer-specific lists: my, notices.
func (r *replayed) viewerLists(vw *View, A []*Assignment, v string, children map[string][]string) {
	items := vw.Items
	visible := func(a *Assignment) bool { it, ok := items[a.Item]; return ok && !it.Hidden }
	// (153 b) a held topic is ownership only: in my.assignments, received and
	// the pending badge, never in a status-based list or count
	notTopic := func(a *Assignment) bool { return items[a.Item].Kind != "topic" }
	byRank := func(l []*Assignment) {
		sort.SliceStable(l, func(i, j int) bool { return rank[l[i].Status] < rank[l[j].Status] })
	}
	byUrgency := func(l []*Assignment) { // priority desc, then due asc (none last), then status
		sort.SliceStable(l, func(i, j int) bool {
			ix, iy := items[l[i].Item], items[l[j].Item]
			if ix.PriorityLevel != iy.PriorityLevel {
				return ix.PriorityLevel > iy.PriorityLevel
			}
			dx, dy := "9999", "9999"
			if ix.Due != nil {
				dx = *ix.Due
			}
			if iy.Due != nil {
				dy = *iy.Due
			}
			if dx != dy {
				return dx < dy
			}
			return rank[l[i].Status] < rank[l[j].Status]
		})
	}
	mine := filter(A, func(a *Assignment) bool { return a.To == v && a.State == "live" && visible(a) })
	pendingToMe := filter(A, func(a *Assignment) bool { return a.To == v && a.State == "pending" && visible(a) })
	answered := filter(A, func(a *Assignment) bool {
		return a.To == v && !a.Forced && a.State != "pending" && (a.Accepted != nil || a.State == "declined") && visible(a)
	})
	sent := filter(A, func(a *Assignment) bool { return a.Sender == v && a.To != v && !a.Forced && visible(a) })
	// the assigner's review list; a self-assigned in-review is its holder's
	// to resolve as its assigner. An org superior resolves one from the item.
	confirms := filter(A, func(a *Assignment) bool {
		return a.By == v && a.State == "live" && a.Status == "in-review"
	})
	my := My{Given: []string{}, Created: []string{}, Team: []Team{}, Badge: []string{},
		Requests: MyReqs{Incoming: []string{}, Outgoing: []string{}}}
	for _, rid := range r.S.rorder {
		q := r.S.reqs[rid]
		it := r.S.items[q.item]
		if q.state != "pending" || it == nil || it.hidden {
			continue
		}
		if q.by == v {
			my.Requests.Outgoing = append(my.Requests.Outgoing, rid)
		} else if q.holder == v || it.author == v || r.S.creatorGone(it, v) {
			my.Requests.Incoming = append(my.Requests.Incoming, rid)
		}
	}
	for _, id := range r.S.iorder {
		it := items[id]
		if it.Hidden {
			continue
		}
		given, open := false, false
		for _, a := range A {
			if a.Item != id || (a.State != "live" && a.State != "pending") {
				continue
			}
			open = true
			given = given || ((a.By == v || a.Sender == v) && a.To != v)
		}
		if given {
			my.Given = append(my.Given, id)
		}
		if it.Author == v && it.Kind != "topic" && !open {
			my.Created = append(my.Created, id)
		}
	}

	// Notices are derived, never events. accepted: to the accepter's lead at
	// accept time; handoff: to the original assigner when a handoff is
	// accepted; done / blocked / dropped: to the assigner when someone else
	// set that status on a live assignment (an in-review one is in the
	// confirm list);
	// declined / returned (285): to the sender, and for a returned handoff
	// also to the original assigner (291).
	vw.Notices = []Notice{}
	for _, a := range A {
		base := Notice{Assignment: a.ID, Item: a.Item, To: a.To, By: a.By, Sender: a.Sender, State: a.State}
		if a.Accepted != nil {
			nt := base
			nt.TS = a.Accepted.TS
			if a.LeadAtAccept != nil && *a.LeadAtAccept == v {
				nt.Key, nt.Kind = "acc:"+a.ID, "accepted"
				vw.Notices = append(vw.Notices, nt)
			} else if o, ok := vw.Assignments[deref(a.HandoffOf)]; a.HandoffOf != nil && ok && o.By == v {
				nt.Key, nt.Kind, nt.From, nt.HasFrom = "ho:"+a.ID, "handoff", a.HandoffFrom, true
				vw.Notices = append(vw.Notices, nt)
			}
		}
		if a.By == v && a.To != v && a.State == "live" && (wrapped(a.Status) || a.Status == "blocked") &&
			a.StatusBy != nil && *a.StatusBy != v {
			nt := base
			nt.TS, nt.Kind = a.LastUpdate, a.Status
			nt.Key = "w:" + a.ID + ":" + a.Status + ":" + a.LastUpdate
			vw.Notices = append(vw.Notices, nt)
		}
		if a.To == v || a.Ended == nil {
			continue
		}
		nt := base
		nt.TS, nt.EndedBy, nt.Note, nt.From, nt.Restores = a.Ended.TS, a.Ended.By, a.AnswerNote, a.HandoffFrom, a.Restores
		nt.HasFrom, nt.Answered = true, true
		if a.State == "declined" && a.Sender == v {
			d := nt
			d.Key, d.Kind = "dec:"+a.ID, "declined"
			vw.Notices = append(vw.Notices, d)
		}
		if a.State == "returned" && (a.Sender == v || (a.HandoffOf != nil && a.By == v)) && a.Ended.By != v {
			d := nt
			d.Key, d.Kind = "ret:"+a.ID, "returned"
			vw.Notices = append(vw.Notices, d)
		}
	}

	// The team roll-up: the viewer's subtree in tree order, then for an admin
	// every other live member, walked from the org-tree roots.
	today := ""
	if vw.Now != "" {
		today = vw.Now[:10]
	}
	R := vw.Viewer.Reach
	inTeam := map[string]bool{v: true}
	teamRow := func(id string, depth int, outside bool) {
		inTeam[id] = true
		recs := filter(A, func(a *Assignment) bool { return a.To == id && visible(a) && notTopic(a) })
		open := filter(recs, func(a *Assignment) bool { return a.State == "live" && !wrapped(a.Status) })
		byRank(open)
		pend := filter(recs, func(a *Assignment) bool { return a.State == "pending" })
		waiting := filter(A, func(a *Assignment) bool {
			return a.Sender == id && a.To != id && a.State == "pending" && visible(a) && notTopic(a)
		})
		t := Team{ID: id, Depth: depth, Outside: outside, Open: ids(open), Pending: ids(pend), Waiting: ids(waiting),
			Counts: map[string]int{}}
		var last time.Time
		for _, a := range recs {
			if a.lastUpdate.After(last) {
				last = a.lastUpdate
			}
			if a.State != "live" {
				continue
			}
			if a.Fallback {
				if !wrapped(a.Status) {
					t.Fallback++
				}
				continue
			}
			t.Counts[a.Status]++
			if !teamLoad[a.Status] {
				continue
			}
			t.Load++
			if a.Stale {
				t.Stale++
			}
			if due := items[a.Item].Due; today != "" && due != nil && *due != "" && *due < today {
				t.Overdue++
			}
		}
		if len(recs) > 0 {
			s := ts(last)
			t.Last = &s
		}
		my.Team = append(my.Team, t)
	}
	var walk func(lead string)
	walk = func(lead string) {
		for _, id := range children[lead] {
			d, ok := R[id]
			if inTeam[id] || !ok {
				continue
			}
			teamRow(id, d, false)
			walk(id)
		}
	}
	walk(v)
	if r.S.admins[v] {
		var outside func(list []string, depth int)
		outside = func(list []string, depth int) {
			for _, id := range list {
				if inTeam[id] {
					continue
				}
				inTeam[id] = true // a removed root is passed through, not shown
				if r.S.liveMember(id) {
					teamRow(id, depth, true)
				}
				outside(children[id], depth+1)
			}
		}
		var roots []string
		for _, id := range r.S.morder {
			if len(r.S.members[id].leads) == 0 {
				roots = append(roots, id)
			}
		}
		outside(roots, 0)
		// a member no root reaches (a lead chain through a removed lead) roots
		// its own branch
		for _, id := range r.S.morder {
			if r.S.liveMember(id) {
				outside([]string{id}, 0)
			}
		}
	}

	for _, a := range mine {
		if a.By != v && a.Forced && a.Status == "todo" && notTopic(a) {
			my.Badge = append(my.Badge, "a:"+a.ID)
		}
	}
	for _, a := range pendingToMe {
		my.Badge = append(my.Badge, "p:"+a.ID)
	}
	for _, rid := range my.Requests.Incoming {
		my.Badge = append(my.Badge, "q:"+rid)
	}
	for _, nt := range vw.Notices {
		my.Badge = append(my.Badge, nt.Key)
	}

	// The engine sorts mine and pendingToMe in place: the work list sorts the
	// rank-sorted assignments by urgency, and received.pending is the
	// urgency-sorted list.
	byRank(mine)
	my.Assignments = ids(mine)
	work := filter(mine, func(a *Assignment) bool { return !wrapped(a.Status) && a.Status != "in-review" && notTopic(a) })
	byUrgency(work)
	byUrgency(pendingToMe)
	my.Today = Today{Work: ids(work), Pending: ids(pendingToMe), Confirms: ids(confirms)}
	my.Received = Received{Pending: ids(pendingToMe), Answered: ids(answered), Sent: ids(sent)}
	my.Related, my.CCNotices = r.related(vw, v)
	vw.My = my
}

// related derives the viewer's Related lists and CC notices.
func (r *replayed) related(vw *View, v string) (Related, []CCNotice) {
	S := r.S
	rel := Related{CC: []string{}, Mentioned: []string{}, Closed: []string{}}
	notices := []CCNotice{}
	// involved: the viewer created the item or holds a live or pending
	// record on it; those items show in the viewer's own scopes.
	involved := func(it *item) bool {
		if it.author == v {
			return true
		}
		for _, x := range S.recsOn(it.id) {
			if x.to == v && (x.state == "live" || x.state == "pending") {
				return true
			}
		}
		return false
	}
	shown := func(it *item) bool { return !it.hidden && !involved(it) }
	done := func(id string) bool { st := vw.Items[id].Status; return st != nil && wrapped(*st) }
	ccOf := func(it *item) *ccEntry {
		for i := range it.cc {
			if it.cc[i].member == v {
				return &it.cc[i]
			}
		}
		return nil
	}
	// written is the event that set a register's shown value, else first.
	written := func(key string, first *node) *node {
		if len(S.reg[key]) > 0 {
			return S.regWinner(key)
		}
		return first
	}
	type dated struct {
		id string
		at time.Time
	}
	// mentionedIn: the shown comments by others that mention the viewer, by
	// item, so the item walk does not rescan every comment.
	mentionedIn := map[string][]string{}
	for _, cid := range S.corder {
		if q := S.comments[cid]; !q.hidden && q.author != v && contains(q.mentions, v) {
			mentionedIn[q.item] = append(mentionedIn[q.item], cid)
		}
	}
	var cc, men []dated
	for _, id := range S.iorder {
		it := S.items[id]
		if !shown(it) {
			continue
		}
		if e := ccOf(it); e != nil {
			if done(id) {
				rel.Closed = append(rel.Closed, id)
			} else {
				cc = append(cc, dated{id, e.since.ts})
			}
			continue
		}
		var at time.Time
		found := false
		if contains(it.mentions, v) && it.mentionsAt != nil {
			at, found = it.mentionsAt.ts, true
		}
		for _, cid := range mentionedIn[id] {
			if t := written("cm:"+cid, r.byID[cid]).ts; !found || t.After(at) {
				at, found = t, true
			}
		}
		if !found {
			continue
		}
		if done(id) {
			rel.Closed = append(rel.Closed, id)
		} else {
			men = append(men, dated{id, at})
		}
	}
	for _, l := range []*[]dated{&cc, &men} {
		x := *l
		sort.SliceStable(x, func(i, j int) bool { return x[i].at.After(x[j].at) })
	}
	for _, d := range cc {
		rel.CC = append(rel.CC, d.id)
	}
	for _, d := range men {
		rel.Mentioned = append(rel.Mentioned, d.id)
	}

	for _, n := range r.order {
		if n.status != "applied" || n.member == v {
			continue
		}
		switch n.typ {
		case TypeItemStatus, TypeItemClose, TypeItemConfirm, TypeItemReject, TypeItemReopen, TypeCommentAdd:
		default:
			continue
		}
		it := S.items[n.p.str("item")]
		if it == nil || !shown(it) {
			continue
		}
		e := ccOf(it)
		if e == nil || n.pos <= e.since.pos {
			continue
		}
		nt := CCNotice{Key: "cc:" + n.id, Type: n.typ, Item: it.id, Event: n.id, By: n.member, TS: ts(n.ts)}
		if n.typ == TypeCommentAdd {
			q := S.comments[n.id]
			if q == nil || q.hidden || contains(q.mentions, v) {
				continue
			}
			if to := S.comments[q.replyTo]; to != nil && to.author == v {
				continue
			}
		} else {
			who := n.member
			if n.typ != TypeItemClose && n.p.truthy("assignee") {
				who = n.p.str("assignee")
			}
			nt.To = &who
			if n.typ == TypeItemStatus {
				nt.Status = nz(n.p.str("status"))
			}
		}
		notices = append(notices, nt)
	}
	return rel, notices
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
