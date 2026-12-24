package wstracker

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsledger"
)

// check judges a domain event against the state folded from its causal
// past. It returns the flagged reason in the reference engine's words, or ""
// when the event is valid. The envelope, signer, and membership rules are
// the protocol's and are not repeated here.
func (s *state) check(n *node) rejection {
	p, a := n.p, n.member
	if !contains(origins, n.origin) {
		return "origin must be human, agent or agent-auto"
	}
	if n.origin == OriginAgentAuto {
		switch n.typ {
		case TypeItemAccept, TypeItemDecline, TypeItemReturn, TypeItemHandoff:
			return "an agent never accepts, declines, returns or hands off an assignment on its own (agent-auto is invalid here)"
		case TypeItemStatus, TypeItemClose:
			if n.typ == TypeItemStatus && p.truthy("assignee") && p.disp("assignee") != a {
				return "agent-auto is limited to item.status and item.close on the author's own assignment"
			}
		default:
			return "agent-auto is limited to item.status and item.close on the author's own assignment"
		}
	}
	needIt := func() (*item, rejection) { return s.needItem(p.disp("item"), "item") }

	switch n.typ {
	case TypeItemCreate:
		if !p.truthy("title") {
			return "title required"
		}
		if k, ok := p["kind"].(string); !ok || !contains(kinds, k) {
			return "kind must be task, todo or topic"
		}
		if r := s.checkFields(p); r != "" {
			return r
		}
		if n.synthetic && p.has("stage") {
			return retiredStage
		}
		if !p.null("stage") {
			if p["kind"] == "topic" {
				return "topics have no stage"
			}
			if p["stage"] != "review" {
				return stageShape
			}
		}
		if r := s.checkExtras(p, nil); r != "" {
			return r
		}
		if p.truthy("parent") {
			par, r := s.needItem(p.disp("parent"), "parent")
			if r != "" {
				return r
			}
			if par.hidden {
				return rejection("parent " + par.alias + " is hidden")
			}
			if r := s.needCreatorOrAssignee(par, a, "parent "); r != "" {
				return r
			}
		}
		// (528) the sibling it follows; null or "" = first. An anchor that is
		// not a sibling when the view is built falls back to the end.
		if _, ok := p["after"].(string); !ok && !p.null("after") {
			return "after must be a sibling item id"
		}

	case TypeItemEdit:
		it, r := needIt()
		if r != "" {
			return r
		}
		// The creator or a live assignee edits every field.
		if r := s.needCreatorOrAssignee(it, a, ""); r != "" && !s.creatorGone(it, a) {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		any := false
		for _, f := range itemFields {
			any = any || p.has(f)
		}
		if !any {
			return rejection("nothing to edit (" + strings.Join(editFields, ", ") + ")")
		}
		if p.has("priority") && p.null("priority") {
			return "priority cannot be cleared; set a level"
		}
		if r := s.checkFields(p); r != "" {
			return r
		}
		if n.synthetic && p.has("stage") {
			return retiredStage
		}
		if p.has("stage") {
			if r := s.checkStage(it, p); r != "" {
				return r
			}
		}
		if (!p.null("mentions") || !p.null("attachments")) && !p.has("body") {
			return "mentions and attachments go with a body edit"
		}
		if !p.null("refs") && !p.has("body") {
			return "refs go with a body edit"
		}
		// base is the body revision the editor saw; an id naming no body
		// write folds as a whole replace, so only its shape is checked.
		if !p.null("base") {
			if !p.has("body") {
				return "base goes with a body edit"
			}
			l, ok := p.list("base")
			if !ok {
				return baseShape
			}
			for _, x := range l {
				if _, ok := x.(string); !ok {
					return baseShape
				}
			}
		}
		return s.checkExtras(p, it.attachments)

	case TypeItemHide:
		it, r := needIt()
		if r != "" {
			return r
		}
		if !s.canSetItemHidden(it, a) {
			return rejection("only the creator (" + it.author + ") hides " + it.alias)
		}
		if it.hidden {
			return rejection(it.alias + " is already hidden")
		}
		var open []string
		for _, x := range s.openRecs(it.id) {
			if x.to != a && !wrapped(x.status) {
				open = append(open, x.to)
			}
		}
		if len(open) > 0 {
			return rejection("unassign the open assignments first (" + strings.Join(open, ", ") + ")")
		}

	case TypeItemUnhide:
		it, r := needIt()
		if r != "" {
			return r
		}
		if !s.canSetItemHidden(it, a) {
			return rejection("only the creator (" + it.author + ") unhides " + it.alias)
		}
		if !it.hidden {
			return rejection(it.alias + " is not hidden")
		}
		if s.itemParentHidden(it) {
			return "unhide the parent first"
		}

	case TypeItemMove:
		return s.checkMove(p, a)

	case TypeItemAssign:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		if it.author != a && !s.creatorGone(it, a) {
			return rejection("only the creator (" + it.author + ") assigns " + it.alias + "; an assignee hands off their own assignment with item.handoff")
		}
		completion := "assignee"
		if p.truthy("completion") {
			completion = jsString(p["completion"])
		}
		if completion != "assignee" && completion != "assigner" {
			return "completion must be assignee or assigner"
		}
		if it.kind == "topic" {
			if r := s.checkTopicAssign(it, p); r != "" {
				return r
			}
		}
		if !p.null("targets") {
			if !p.null("mode") {
				return "item.assign takes targets or mode, not both"
			}
			return s.checkTargets(it, a, p)
		}
		switch p["mode"] {
		case "all": // the older form of a rule rooted at the author
			levels, _ := p["levels"].(float64)
			if !(levels >= 1) {
				return "levels must be >= 1"
			}
			if len(s.reach(a, levels)) == 0 {
				return rejection("nobody is within " + jsNum(levels) + " levels below " + a)
			}
			for _, x := range s.liveRules(it.id) {
				existing := *x
				if existing.assignRoot != "" {
					existing.root = existing.assignRoot
				}
				if x.by != a || !s.ruleCovers(&existing, &rule{root: a, levels: levels}) {
					continue
				}
				if existing.root == a && existing.levels != 0 {
					return rejection("already assigned to everyone within " + jsNum(x.levels) + " levels (" + alias(x.id) + ")")
				}
				return rejection("the rule rooted at " + a + " is already covered by " + alias(x.id))
			}
		case "chosen": // anyone: below the author = forced (live), anyone else = pending
			ppl := p.strList("people")
			if len(ppl) == 0 {
				return "choose at least one person"
			}
			free := false
			for _, x := range ppl {
				if x != a && !s.liveMember(x) {
					return rejection(x + " is not a member")
				}
			}
			for _, x := range ppl {
				free = free || s.openRec(it.id, x) == nil
			}
			if !free {
				return "everyone chosen already holds a live or pending assignment"
			}
		default:
			return "mode must be all or chosen"
		}

	case TypeItemHandoff:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		from := a
		if p.truthy("assignee") {
			from = p.disp("assignee")
		}
		if from != a && !s.admins[a] { // (286) an admin may hand off any member's live assignment
			return rejection("only the assignee (" + from + ") hands off their assignment; an admin may hand off any member's")
		}
		rc, r := s.needRec(it, from)
		if r != "" {
			return r
		}
		if rc.fallback {
			return rejection(from + " holds " + it.alias + " only because nobody else does; assign it instead")
		}
		if wrapped(rc.status) {
			return rejection("assignment is " + rc.status + "; nothing to hand off")
		}
		if !p.truthy("to") {
			return "to required"
		}
		to := p.disp("to")
		if to == from {
			return "hand off to someone else"
		}
		if r := s.needMember(to); r != "" {
			return r
		}
		if s.openRec(it.id, to) != nil {
			return rejection(to + " already holds a live or pending assignment on " + it.alias)
		}
		for _, x := range s.byItem[it.id] {
			if x.handoffOf == rc.id && x.state == "pending" {
				return rejection("a handoff of this assignment to " + x.to + " is already pending (" + alias(x.via) + ")")
			}
		}

	case TypeItemOpen:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		if it.author != a && !s.creatorGone(it, a) {
			return rejection("only the creator (" + it.author + ") opens " + it.alias + " for claiming")
		}
		if it.kind == "topic" {
			return "a topic is not opened for claiming; its creator assigns its one holder"
		}
		if sc := p["scope"]; sc != ScopeTeam && sc != ScopeStore {
			return "scope must be team (the opener's org subtree) or store (every member)"
		}
		if o := s.activeOpen(it); o != nil {
			return rejection(it.alias + " is already open (" + o.node.alias + ")")
		}
		if held := s.holders(it); len(held) > 0 {
			return rejection(it.alias + " has live or pending assignments (" + strings.Join(held, ", ") + "); only a task nobody else holds is opened")
		}
		if fb := s.liveFallback(it.id); fb != nil && wrapped(fb.status) {
			return rejection(it.alias + " is " + fb.status + "; nothing to open")
		}

	case TypeItemUnopen:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.author != a && !s.creatorGone(it, a) {
			return rejection("only the creator (" + it.author + ") withdraws the opening of " + it.alias)
		}
		if s.activeOpen(it) == nil {
			return s.notOpen(it)
		}

	case TypeItemClaim:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		o := s.activeOpen(it)
		if o == nil {
			return s.notOpen(it)
		}
		if fb := s.liveFallback(it.id); fb.to == a {
			return rejection(a + " already holds " + it.alias)
		}
		if !s.inScope(o, a) {
			return rejection(a + " is not in " + o.by + "'s org subtree; " + it.alias + " is open to that team only")
		}

	case TypeItemRequest:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		if !p.truthy("assignee") {
			return "assignee required (the holder of the assignment to take)"
		}
		who := p.disp("assignee")
		if who == a {
			return rejection(a + " cannot request their own assignment")
		}
		rc, r := s.needRec(it, who)
		if r != "" {
			return r
		}
		if rc.fallback {
			return rejection(who + " holds " + it.alias + " only because nobody else does; it is taken by a claim once its creator opens it")
		}
		if wrapped(rc.status) {
			return rejection("assignment is " + rc.status + "; nothing to take")
		}
		if s.openRec(it.id, a) != nil {
			return rejection(a + " already holds a live or pending assignment on " + it.alias)
		}
		for _, id := range s.rorder {
			if q := s.reqs[id]; q.by == a && q.of == rc.id && q.state == "pending" {
				return rejection(a + "'s request for " + who + "'s assignment on " + it.alias + " is already pending (" + alias(q.id) + ")")
			}
		}

	case TypeItemApprove, TypeItemDeny:
		it, r := needIt()
		if r != "" {
			return r
		}
		q, r := s.needReq(it, p)
		if r != "" {
			return r
		}
		if q.state != "pending" {
			return s.reqEnded(q)
		}
		if a != q.holder && it.author != a && !s.creatorGone(it, a) {
			verb := "approves"
			if n.typ == TypeItemDeny {
				verb = "denies"
			}
			return rejection("only " + q.holder + " (the assignment's holder) or the creator (" + it.author + ") " + verb + " " + alias(q.id))
		}
		// A wrapped-up record stays live, so its pending requests never
		// lapse; approving one would hand over finished work. A denial
		// stays open.
		if n.typ == TypeItemApprove {
			if r := s.takeWrapped(q); r != "" {
				return r
			}
		}

	case TypeItemUnrequest:
		it, r := needIt()
		if r != "" {
			return r
		}
		q, r := s.needReq(it, p)
		if r != "" {
			return r
		}
		if q.state != "pending" {
			return s.reqEnded(q)
		}
		if q.by != a {
			return rejection("only the requester (" + q.by + ") withdraws " + alias(q.id))
		}

	case TypeItemCC, TypeItemUncc:
		// Open to every member, whoever may edit the item: a CC carries no
		// duty. Adding a member already CC'd, or removing one who is not, is
		// a no-op. A removed member's CC may still be removed.
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		m, ok := p["member"].(string)
		if !ok || m == "" {
			return "member must be a member id"
		}
		if n.typ == TypeItemCC {
			return s.needMember(m)
		}
		if s.members[m] == nil {
			return rejection(`unknown member "` + m + `"`)
		}

	case TypeItemCCOrg, TypeItemUnccOrg:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection(it.alias + " is hidden")
		}
		orgID, ok := p["org"].(string)
		if !ok || orgID == "" {
			return "org must be an org id"
		}
		o, r := s.needOrg(orgID, n.typ == TypeItemCCOrg)
		if r != "" {
			return r
		}
		if n.typ == TypeItemCCOrg && o.head == "" {
			return rejection("org " + orgID + " (" + o.name + ") is vacant")
		}

	case TypeItemAccept, TypeItemDecline:
		it, r := needIt()
		if r != "" {
			return r
		}
		if s.pendingRec(it.id, a) == nil {
			if s.liveRec(it.id, a) != nil {
				return rejection(a + "'s assignment on " + it.alias + " is already live")
			}
			return rejection(a + " has no pending assignment on " + it.alias)
		}
		// A wrapped-up record stays live, so a pending handoff of it never
		// lapses; accepting one would take over finished work. A decline
		// stays open.
		if n.typ == TypeItemAccept {
			if r := s.handoffWrapped(it.id, a); r != "" {
				return r
			}
		}

	case TypeItemReturn:
		it, r := needIt()
		if r != "" {
			return r
		}
		// an accepted assignment, and an accepted rule rooted at the assignee
		who := p.disp("assignee")
		rc := s.liveRec(it.id, who)
		if rc != nil && rc.fallback {
			rc = nil // nobody else holds it: nothing to return
		}
		rq := s.acceptedReq(it.id, who)
		if rc == nil && rq == nil {
			if !p.truthy("assignee") {
				who = "?"
			}
			return rejection(who + " has no live assignment on " + it.alias)
		}
		to := who
		if rc != nil {
			to = rc.to
		}
		lead := ""
		if m := s.members[to]; m != nil {
			lead = m.lead()
		}
		if lead != a {
			l := lead
			if l == "" {
				l = "none: " + to + " is a root"
			}
			return rejection("only " + to + "'s direct lead (" + l + ") returns an accepted assignment")
		}
		if rq == nil && rc.accepted == nil {
			return rejection(rc.to + "'s assignment was forced by " + rc.by + " (their lead chain); only an accepted one is returnable")
		}

	case TypeItemUnassign:
		it, r := needIt()
		if r != "" {
			return r
		}
		if !p.null("rule") { // one rule of the author's, with its request and records
			if p.truthy("assignee") {
				return "item.unassign takes assignee or rule, not both"
			}
			id, ok := p["rule"].(string)
			if !ok {
				return "rule must be a rule id"
			}
			ru := s.ruleByID[id]
			if ru == nil || ru.item != it.id || ru.ended != "" {
				return rejection(alias(id) + " is not an open rule on " + it.alias)
			}
			if ru.by != a {
				return rejection("only the rule's author (" + ru.by + ") ends " + alias(id))
			}
			if !p.null("root") && p["root"] != ru.assignRoot {
				return rejection(alias(id) + " is rooted at " + ru.assignRoot + ", not " + p.disp("root"))
			}
		} else if !p.null("root") { // the author's rules rooted at root, with their requests and records
			if p.truthy("assignee") {
				return "item.unassign takes assignee or root, not both"
			}
			has := false
			for _, x := range s.openRules(it.id) {
				has = has || x.by == a && x.assignRoot == p.str("root")
			}
			if !has {
				return rejection(a + " has no rule rooted at " + p.disp("root") + " on " + it.alias)
			}
		} else if p.truthy("assignee") {
			who := p.disp("assignee")
			rc := s.openRec(it.id, who)
			if rc == nil {
				return rejection(who + " has no live or pending assignment on " + it.alias)
			}
			departed := (s.members[rc.to] != nil && s.members[rc.to].removed != nil) || (s.members[rc.by] != nil && s.members[rc.by].removed != nil)
			holder := it.kind == "topic" && rc.to == a && rc.state == "live" // (153 b) the holder releases a topic
			if rc.by != a && !(rc.state == "pending" && rc.sender == a) && !(s.admins[a] && departed) && !holder {
				extra := ""
				if rc.state == "pending" && rc.sender != rc.by {
					extra = " (or " + rc.sender + " withdraws)"
				}
				return rejection("only the assigner (" + rc.by + ") unassigns" + extra)
			}
		} else {
			has := false
			for _, x := range s.openRecs(it.id) {
				has = has || x.by == a || (x.state == "pending" && x.sender == a)
			}
			for _, x := range s.openRules(it.id) {
				has = has || x.by == a
			}
			if !has {
				return rejection(a + " has no assignments to withdraw on " + it.alias)
			}
		}

	case TypeItemStatus:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.kind == "topic" {
			return "topics have no status"
		}
		st, _ := p["status"].(string)
		who := a
		if p.truthy("assignee") {
			who = p.disp("assignee")
		}
		if who != a {
			return s.checkStatusOf(it, a, who, st)
		}
		if !contains(settable, st) {
			return "status must be idea, todo, doing, blocked, in-review or dropped (done goes through item.close)"
		}
		rc, r := s.needRec(it, a)
		if r != "" {
			return r
		}
		if wrapped(rc.status) {
			return rejection("assignment is " + rc.status + "; reopen it first")
		}
		if st == "dropped" && rc.completion == "assigner" && rc.by != a {
			return rejection("the assigner (" + rc.by + ") confirms this assignment; only they or an org superior of " + a + " drop it")
		}

	case TypeItemClose:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.kind == "topic" {
			return "topics have no status"
		}
		rc, r := s.needRec(it, a)
		if r != "" {
			return r
		}
		if rc.status == "done" {
			return "assignment is already done"
		}
		if rc.status == "dropped" {
			return "assignment is dropped; reopen it first"
		}
		if rc.status == "in-review" && rc.completion == "assigner" {
			return rejection("already in review by " + rc.by)
		}

	case TypeItemConfirm, TypeItemReject:
		it, r := needIt()
		if r != "" {
			return r
		}
		who := p.disp("assignee")
		rc := s.liveRec(it.id, who)
		if rc == nil {
			return rejection("no live assignment of " + it.alias + " to " + who)
		}
		if rc.by != a && !s.below(a, rc.to) {
			verb := "rejects"
			if n.typ == TypeItemConfirm {
				verb = "confirms"
			}
			return rejection("only the assigner (" + rc.by + ") or an org superior of " + rc.to + " " + verb)
		}
		if rc.status != "in-review" {
			return rejection("assignment is " + rc.status + ", not in review")
		}

	case TypeItemReopen:
		it, r := needIt()
		if r != "" {
			return r
		}
		who := a
		if p.truthy("assignee") {
			who = p.disp("assignee")
		}
		rc := s.liveRec(it.id, who)
		if rc == nil {
			return s.notAssignee(it, who)
		}
		if rc.by != a && rc.to != a {
			return rejection("only the assigner (" + rc.by + ") or the assignee (" + rc.to + ") reopens")
		}
		if !wrapped(rc.status) {
			return rejection("assignment is " + rc.status + ", not done or dropped")
		}

	case TypeCommentAdd:
		it, r := needIt()
		if r != "" {
			return r
		}
		if it.hidden {
			return rejection("thread " + it.alias + " is hidden")
		}
		if !p.truthy("body") {
			return "body required"
		}
		if r := s.checkExtras(p, nil); r != "" {
			return r
		}
		if p.truthy("reply_to") {
			q := s.comments[p.disp("reply_to")]
			if q == nil {
				return rejection("reply_to " + alias(p.disp("reply_to")) + " is not a comment its author had seen")
			}
			if q.item != p.disp("item") {
				return "reply_to must be in the same thread"
			}
			if q.hidden {
				return "cannot reply to a hidden comment"
			}
		}

	case TypeCommentEdit, TypeCommentHide, TypeCommentUnhide:
		q := s.comments[p.disp("comment")]
		if q == nil {
			return rejection("comment " + alias(p.disp("comment")) + " is not in the state its author had seen")
		}
		if q.author != a {
			verb := "hides"
			switch n.typ {
			case TypeCommentEdit:
				verb = "edits"
			case TypeCommentUnhide:
				verb = "unhides"
			}
			return rejection("only the comment author (" + q.author + ") " + verb + " it")
		}
		if n.typ == TypeCommentUnhide {
			if !q.hidden {
				return "comment is not hidden"
			}
			break
		}
		if q.hidden {
			return "comment is already hidden"
		}
		if n.typ == TypeCommentEdit && !p.truthy("body") {
			return "body required"
		}
		if n.typ == TypeCommentEdit {
			return s.checkExtras(p, q.attachments)
		}

	case TypeMemberProfile:
		who := a
		if !p.null("member") {
			who = p.disp("member")
		}
		if r := checkProfile(p["profile"], false); r != "" {
			return r
		}
		if r := s.needMember(who); r != "" {
			return r
		}
		if who != a && !s.admins[a] {
			return rejection("only an admin changes another member's profile (" + a + " is not an admin)")
		}

	case TypeSetLead:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		if r := s.needMember(p.disp("member")); r != "" {
			return r
		}
		return s.checkLeads(p.disp("member"), p)

	case TypeOrgSet:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		return s.checkOrgSet(p)

	case TypeOrgRemove:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		orgID, ok := p["org"].(string)
		if !ok || orgID == "" {
			return "org must be an org id"
		}
		_, r := s.needOrg(orgID, true)
		return r

	case TypeSetPriorityLevels:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		names, ok := p.list("names")
		if !ok || len(names) == 0 {
			return "names must be a non-empty list (lowest to highest)"
		}
		if len(names) > 9 {
			return "at most 9 priority levels"
		}
		for _, x := range names {
			if str, ok := x.(string); !ok || strings.TrimSpace(str) == "" {
				return "every level needs a display name"
			}
		}
		if d, ok := p.intOf("default"); !ok || d < 0 || d >= len(names) {
			return rejection("default must be a level 0.." + itoa(len(names)-1))
		}

	case TypeSetAttachmentLimit:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		if _, ok := p.posIntOf("max_bytes"); !ok {
			return "max_bytes must be a positive integer (bytes)"
		}

	case TypeAddLabel:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		if r := s.checkLabelName(p, ""); r != "" {
			return r
		}
		if !isColor(p["color"]) {
			return "color must be #rrggbb in lowercase hex"
		}

	case TypeEditLabel:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		l, r := s.needLabel(p)
		if r != "" {
			return r
		}
		if !p.has("name") && !p.has("color") {
			return "nothing to edit (name, color)"
		}
		if p.has("name") {
			if r := s.checkLabelName(p, l.id); r != "" {
				return r
			}
		}
		if p.has("color") && !isColor(p["color"]) {
			return "color must be #rrggbb in lowercase hex"
		}

	case TypeRemoveLabel:
		if r := s.needAdmin(a); r != "" {
			return r
		}
		if _, r := s.needLabel(p); r != "" {
			return r
		}

	default:
		return rejection(`unknown event type "` + n.typ + `"`)
	}
	return ""
}

// isIdentity reports a protocol-owned identity event type.
func isIdentity(t string) bool {
	switch t {
	case wsledger.TypeMemberJoin, wsledger.TypeAddAdmin, wsledger.TypeRemoveAdmin,
		wsledger.TypeAddKey, wsledger.TypeRevokeKey, wsledger.TypeRemoveMember:
		return true
	}
	return false
}
