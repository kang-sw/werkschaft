package wstracker

import (
	"math"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsledger"
)

func itoa(i int) string { return strconv.Itoa(i) }

// rejection carries a flagged reason out of a rule check.
type rejection string

func (s *state) needItem(id, what string) (*item, rejection) {
	if it := s.items[id]; it != nil {
		return it, ""
	}
	return nil, rejection(what + " " + alias(id) + " is not in the state its author had seen")
}

func (s *state) needMember(id string) rejection {
	m := s.members[id]
	if m == nil {
		return rejection(`unknown member "` + id + `"`)
	}
	if m.removed != nil {
		return rejection(id + " was removed (" + m.removed.alias + ")")
	}
	return ""
}

func (s *state) needOrg(id string, live bool) (*org, rejection) {
	o := s.orgs[id]
	if o == nil {
		return nil, rejection(`unknown org "` + id + `"`)
	}
	if live && o.removed != nil {
		return nil, rejection("org " + id + " (" + o.name + ") was removed")
	}
	return o, ""
}

func (s *state) checkOrgName(name, except string) rejection {
	if strings.TrimSpace(name) == "" {
		return "name must be a non-blank string"
	}
	if strings.TrimSpace(name) != name {
		return "name has leading or trailing spaces"
	}
	if o := s.orgNamed(name, except); o != nil {
		return rejection(`org "` + name + `" already exists (` + o.id + ")")
	}
	return ""
}

func (s *state) checkOrgSet(p obj) rejection {
	id, ok := p["org"].(string)
	if !ok || id == "" || !wsledger.ValidID(id) {
		return "org must be a valid org id"
	}
	name, ok := p["name"].(string)
	if !ok {
		return "name must be a non-blank string"
	}
	if r := s.checkOrgName(name, id); r != "" {
		return r
	}
	head, ok := p["head"].(string)
	if !ok {
		return "head must be a member id or an empty string"
	}
	if existing := s.orgs[id]; existing != nil && existing.removed != nil {
		return rejection("org " + id + " (" + existing.name + ") was removed")
	}
	if head != "" {
		if r := s.needMember(head); r != "" {
			return r
		}
		if held := s.orgHeadedBy(head, id); held != nil {
			return rejection(head + " already heads org " + held.id + " (" + held.name + ")")
		}
	}
	return ""
}

// creatorGone (208, 292): an admin stands in for a removed creator on
// assign, unassign, edit, hide, and unhide.
func (s *state) creatorGone(it *item, a string) bool {
	cr := s.members[it.author]
	return s.admins[a] && cr != nil && cr.removed != nil
}

func (s *state) canSetItemHidden(it *item, a string) bool {
	return it.author == a || s.creatorGone(it, a)
}

func (s *state) itemParentHidden(it *item) bool {
	par := s.items[it.parent]
	return par != nil && par.hidden
}

// needCreatorOrAssignee is the creator-or-live-assignee rule: a holds it
// when a created it or holds a live assignment on it (the fallback
// included). what prefixes the item in the reason ("parent " on a
// destination, "" on the item itself).
func (s *state) needCreatorOrAssignee(it *item, a, what string) rejection {
	if it.author == a || s.liveRec(it.id, a) != nil {
		return ""
	}
	return rejection(what + it.alias + " is neither assigned to nor created by " + a)
}

// underItem reports that id is it or sits in its subtree, walking parents
// up from id.
func (s *state) underItem(id string, it *item) bool {
	for cur, n := id, 0; cur != "" && n <= len(s.items); n++ {
		if cur == it.id {
			return true
		}
		x := s.items[cur]
		if x == nil {
			return false
		}
		cur = x.parent
	}
	return false
}

// checkMove judges item.move: the item rule (creator or live assignee, the
// creator-gone fallback included), then, only when the parent changes, the
// destination rule (item.create's parent rules; a topic takes children like
// any item), the subtree rule, and the after anchor.
func (s *state) checkMove(p obj, a string) rejection {
	it, r := s.needItem(p.disp("item"), "item")
	if r != "" {
		return r
	}
	if r := s.needCreatorOrAssignee(it, a, ""); r != "" && !s.creatorGone(it, a) {
		return r
	}
	if it.hidden {
		return rejection(it.alias + " is hidden")
	}
	if !p.has("parent") {
		return "parent required (an item id, or null for top level)"
	}
	if _, ok := p["parent"].(string); !ok && !p.null("parent") {
		return "parent must be an item id, or null for top level"
	}
	parent := p.str("parent")
	if parent != it.parent && parent != "" {
		if parent == it.id {
			return rejection(it.alias + " cannot move under itself")
		}
		par, r := s.needItem(parent, "parent")
		if r != "" {
			return r
		}
		if par.hidden {
			return rejection("parent " + par.alias + " is hidden")
		}
		if r := s.needCreatorOrAssignee(par, a, "parent "); r != "" {
			return r
		}
		if s.underItem(par.id, it) {
			return rejection("parent " + par.alias + " is in " + it.alias + "'s own subtree")
		}
	}
	if _, ok := p["after"].(string); !ok && !p.null("after") {
		return "after must be a sibling item id"
	}
	if after := p.str("after"); after != "" {
		if after == it.id {
			return rejection(it.alias + " cannot follow itself")
		}
		sib, r := s.needItem(after, "after")
		if r != "" {
			return r
		}
		if sib.parent != parent {
			at := "the top level"
			if parent != "" {
				at = alias(parent)
			}
			return rejection("after " + sib.alias + " is not a child of " + at)
		}
	}
	return ""
}

func (s *state) needAdmin(a string) rejection {
	if !s.admins[a] {
		return rejection("roles events are admin-only (" + a + " is not an admin)")
	}
	return ""
}

func (s *state) checkLeads(id string, p obj) rejection {
	var leads []string
	if p.truthy("leads") {
		if _, ok := p.list("leads"); !ok {
			return "leads must be a list"
		}
		leads = p.strList("leads")
	}
	if len(leads) > 1 {
		return rejection("leads must have length at most 1 (got " + itoa(len(leads)) + ")")
	}
	for _, l := range leads {
		if !s.liveMember(l) {
			return rejection(`lead "` + l + `" is not a member`)
		}
		if l == id || s.wouldCycle(id, l) {
			return rejection("cycle: " + l + " is already below " + id)
		}
	}
	return ""
}

func (s *state) checkFields(p obj) rejection {
	if p.has("title") && !p.truthy("title") {
		return "title cannot be empty"
	}
	if !p.null("project") {
		if _, ok := p["project"].(string); !ok {
			return "project is one optional free-text string"
		}
	}
	if !p.null("due") && !validDue(p["due"]) {
		return "due is an optional YYYY-MM-DD date"
	}
	if !p.null("start") && !validDue(p["start"]) {
		return "start is an optional YYYY-MM-DD date"
	}
	if !p.null("priority") {
		if v, ok := p.intOf("priority"); !ok || v < 0 || v >= len(s.prio.names) {
			return rejection("priority must be a level 0.." + itoa(len(s.prio.names)-1) + " (" + strings.Join(s.prio.names, " / ") + ")")
		}
	}
	if !p.null("labels") {
		l, ok := p.list("labels")
		if !ok {
			return "labels must be a list of label ids"
		}
		seen := map[string]bool{}
		for _, x := range l {
			id := jsString(x)
			if _, ok := x.(string); !ok || s.labels[id] == nil {
				return rejection(`label "` + id + `" is not in the store's label list`)
			}
			if s.labels[id].removed != nil {
				return rejection("label " + alias(id) + " (" + s.labels[id].name + ") was removed")
			}
			if seen[id] {
				return rejection("label " + alias(id) + " is listed twice")
			}
			seen[id] = true
		}
	}
	return ""
}

// isColor mirrors /^#[0-9a-f]{6}$/: a label colour.
func isColor(v any) bool {
	c, ok := v.(string)
	if !ok || len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range c[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// checkLabelName: a label name is a non-blank string without surrounding
// spaces, unique among the live labels other than except, ignoring case.
func (s *state) checkLabelName(p obj, except string) rejection {
	name, ok := p["name"].(string)
	if !ok || strings.TrimSpace(name) == "" {
		return "name must be a non-blank string"
	}
	if strings.TrimSpace(name) != name {
		return "name has leading or trailing spaces"
	}
	if l := s.labelNamed(name, except); l != nil {
		return rejection(`label "` + name + `" already exists (` + alias(l.id) + ")")
	}
	return ""
}

// needLabel is the live label p.label names.
func (s *state) needLabel(p obj) (*label, rejection) {
	id := p.disp("label")
	l := s.labels[id]
	if l == nil {
		return nil, rejection(`label "` + id + `" is not in the store's label list`)
	}
	if l.removed != nil {
		return nil, rejection("label " + alias(id) + " (" + l.name + ") was removed")
	}
	return l, ""
}

func hasOID(l []attachment, oid string) bool {
	for _, x := range l {
		if x.oid == oid {
			return true
		}
	}
	return false
}

// isOID mirrors /^[0-9a-f]{64}$/: the sha256 of an attachment's content.
func isOID(v any) bool {
	o, ok := v.(string)
	if !ok || len(o) != 64 {
		return false
	}
	for _, c := range o {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// checkExtras (335, 338, 531): mentions is an explicit list of member ids
// (the text keeps @name for display); attachments is metadata only, each
// within attachments.max_bytes; refs is the item ids the text references
// with #ID. All three ride with a body. prior is the target's shown
// attachments in the author's seen state (nil on create and comment.add): an
// oid already there is exempt from the size check, so only an attachment the
// write adds is held to a limit an admin may since have lowered.
func (s *state) checkExtras(p obj, prior []attachment) rejection {
	if !p.null("mentions") {
		l, ok := p.list("mentions")
		if !ok {
			return "mentions must be a list of member ids"
		}
		for _, x := range l {
			id, ok := x.(string)
			if !ok {
				return "mentions must be a list of member ids"
			}
			m := s.members[id]
			if m == nil {
				return rejection(`mentioned "` + id + `" is not a member`)
			}
			if m.removed != nil {
				return rejection("mentioned " + id + " was removed (" + m.removed.alias + ")")
			}
		}
	}
	if !p.null("attachments") {
		const shape = "attachments must be a list of {oid, name, size, mime}"
		l, ok := p.list("attachments")
		if !ok {
			return shape
		}
		for _, x := range l {
			m, ok := x.(map[string]any)
			if !ok {
				return shape
			}
			a := obj(m)
			if !isOID(a["oid"]) {
				return "attachment oid must be the sha256 of the content (64 lowercase hex digits)"
			}
			if !a.truthy("name") || a.str("name") == "" {
				return "attachment name required"
			}
			size, ok := a["size"].(float64)
			if !ok || size != math.Trunc(size) || math.IsInf(size, 0) || size < 0 {
				return "attachment size must be a byte count"
			}
			if !a.truthy("mime") || a.str("mime") == "" {
				return "attachment mime type required"
			}
			if size > s.attMax && !hasOID(prior, a.str("oid")) {
				return rejection(`attachment "` + a.str("name") + `" is ` + jsNum(size) + " bytes, above the store limit of " +
					jsNum(s.attMax) + " bytes (attachments.max_bytes)")
			}
		}
	}
	if !p.null("refs") {
		l, ok := p.list("refs")
		if !ok {
			return "refs must be a list of item ids"
		}
		for _, x := range l {
			id, ok := x.(string)
			if !ok {
				return "refs must be a list of item ids"
			}
			if s.items[id] == nil {
				return rejection("referenced " + alias(id) + " is not an item its author had seen")
			}
		}
	}
	return ""
}

const baseShape = "base must be a list of event ids (the body revision the editor saw)"

const stageShape = "stage must be review (null or absent: todo)"

// retiredStage refuses a new write carrying stage. The review stage is
// retired for the idea status; older events with it still fold (apply).
const retiredStage = "stage is retired; a task before todo is its holder's idea status (item.status)"

// checkStage checks an older item.edit stage change as it was checked when
// stages were written: tasks and todos only, review or null (todo). Moving
// to review needs an item with no live or pending assignment (the fallback
// is neither).
func (s *state) checkStage(it *item, p obj) rejection {
	if it.kind == "topic" {
		return "topics have no stage"
	}
	if p.null("stage") {
		return ""
	}
	if p["stage"] != "review" {
		return stageShape
	}
	var held []string
	for _, x := range s.openRecs(it.id) {
		if !contains(held, x.to) {
			held = append(held, x.to)
		}
	}
	if len(held) > 0 {
		return rejection(it.alias + " has live or pending assignments (" + strings.Join(held, ", ") + "); unassign them before moving it to review")
	}
	return ""
}

const targetShape = "a target is a member id or a rule {root, include_root?, levels?}"

// checkTargets checks item.assign targets (490)-(492): member ids and rules
// {root, include_root?, levels?}, mixed, one rule per root. A rule is
// checked like the older "everyone within N": someone must be in it, and
// the author's live rules must not already cover it.
func (s *state) checkTargets(it *item, a string, p obj) rejection {
	targets, ok := p.list("targets")
	if !ok || len(targets) == 0 {
		return "choose at least one person or rule"
	}
	roots := map[string]bool{}
	rules := 0
	for _, x := range targets {
		if id, ok := x.(string); ok {
			if id != a && !s.liveMember(id) {
				return rejection(id + " is not a member")
			}
			continue
		}
		m, ok := x.(map[string]any)
		root, _ := m["root"].(string)
		if !ok || root == "" {
			return targetShape
		}
		t := obj(m)
		if _, ok := t["include_root"].(bool); !ok && !t.null("include_root") {
			return targetShape
		}
		orgID := ""
		if !t.null("org") {
			orgID, ok = t["org"].(string)
			if !ok || orgID == "" {
				return targetShape
			}
			o, r := s.needOrg(orgID, true)
			if r != "" {
				return r
			}
			if o.head == "" {
				return rejection("org " + orgID + " (" + o.name + ") is vacant")
			}
			if root != o.head {
				return rejection("org " + orgID + " is headed by " + o.head + ", not " + root)
			}
		}
		ru := &rule{root: root, includeRoot: t["include_root"] == true}
		if !t.null("levels") {
			l, ok := t["levels"].(float64)
			if !ok || l != math.Trunc(l) || l < 1 || math.IsInf(l, 0) {
				return "rule levels must be a whole number >= 1"
			}
			ru.levels = l
		}
		if !s.liveMember(root) {
			return rejection(root + " is not a member")
		}
		if roots[root] {
			return rejection("one rule per root in an assign (" + root + ")")
		}
		roots[root] = true
		rules++
		if len(s.coveredBy(ru)) == 0 {
			within := ""
			if ru.levels != 0 {
				within = "within " + jsNum(ru.levels) + " levels "
			}
			return rejection("nobody is " + within + "below " + root)
		}
		for _, y := range s.liveRules(it.id) {
			// An org rule's current root follows its head for extension, but
			// existing-rule overlap is judged from the assign-time shape that an
			// old reader sees. Keep old and new binaries on the same verdict.
			existing := *y
			if existing.assignRoot != "" {
				existing.root = existing.assignRoot
			}
			if y.by == a && s.ruleCovers(&existing, ru) {
				return rejection("the rule rooted at " + root + " is already covered by " + alias(y.id))
			}
		}
	}
	if rules == 0 {
		for _, x := range targets {
			if s.openRec(it.id, jsString(x)) == nil {
				return ""
			}
		}
		return "everyone chosen already holds a live or pending assignment"
	}
	return ""
}

const topicOne = "a topic has one holder: assign it to exactly one person"

// checkTopicAssign (153 b): a topic is held by one person, for ownership
// only. An assign names exactly one member, as targets [id] or mode chosen
// with one person, and only while the topic has no live or pending record
// (a pending handoff included). Its completion is accepted and not stored.
func (s *state) checkTopicAssign(it *item, p obj) rejection {
	one := false
	if !p.null("targets") {
		l, ok := p.list("targets")
		if ok && p.null("mode") && len(l) == 1 {
			_, one = l[0].(string)
		}
	} else if l, ok := p.list("people"); ok && p["mode"] == "chosen" && len(l) == 1 {
		_, one = l[0].(string)
	}
	if !one {
		return topicOne
	}
	var held []string
	for _, x := range s.openRecs(it.id) {
		if !contains(held, x.to) {
			held = append(held, x.to)
		}
	}
	if len(held) > 0 {
		return rejection("topic " + it.alias + " is already held by " + strings.Join(held, ", ") + "; unassign " + held[0] + " first")
	}
	return ""
}

func (s *state) notAssignee(it *item, who string) rejection {
	if r := s.pendingRec(it.id, who); r != nil && s.openRec(it.id, who) == nil {
		// who holds only a rule request, which never holds the item itself.
		if ru := s.ruleByID[r.rule]; ru != nil && !ru.includeRoot {
			return rejection(who + " holds only a pending rule request on " + it.alias + "; accepting it assigns the members below " + who + ", not " + who)
		}
		return rejection(who + " has not accepted the pending rule request on " + it.alias)
	}
	if s.pendingRec(it.id, who) != nil {
		return rejection(who + " has not accepted the pending assignment on " + it.alias)
	}
	var gone *rec // the last ended holding of who's, a fallback left out
	for _, x := range s.byItem[it.id] {
		if x.to == who && x.ended != nil && !x.fallback {
			gone = x
		}
	}
	if gone != nil {
		return rejection(who + "'s assignment on " + it.alias + " ended (" + gone.state + ", " + gone.ended.alias + ")")
	}
	if it.author == who {
		return rejection(who + " created " + it.alias + " but is not assigned to it (self-assign first)")
	}
	return rejection(who + " is not an assignee of " + it.alias)
}

// notOpen is why it cannot be claimed: never opened, or the event that
// ended its opening.
func (s *state) notOpen(it *item) rejection {
	o := it.open
	if o == nil || o.ended == nil && s.liveFallback(it.id) == nil {
		return rejection(it.alias + " is not open for claiming")
	}
	e := o.ended
	switch e.typ {
	case TypeItemClaim:
		return rejection(e.member + " already claimed " + it.alias + " (" + e.alias + ")")
	case TypeItemUnopen:
		return rejection(e.member + " withdrew the opening of " + it.alias + " (" + e.alias + ")")
	case TypeItemAssign:
		return rejection(e.member + " assigned " + it.alias + " (" + e.alias + "), which ended its opening")
	}
	return rejection("the opening of " + it.alias + " ended (" + e.alias + ")")
}

// needReq is the take request p.request names on it.
func (s *state) needReq(it *item, p obj) (*takeReq, rejection) {
	q := s.reqs[p.disp("request")]
	if q == nil || q.item != it.id {
		return nil, rejection(alias(p.disp("request")) + " is not a take request on " + it.alias)
	}
	return q, ""
}

// reqEnded is why q is no longer pending.
func (s *state) reqEnded(q *takeReq) rejection {
	e, rq := q.ended, alias(q.id)
	switch q.state {
	case "approved":
		return rejection(e.member + " already approved " + rq + " (" + e.alias + ")")
	case "denied":
		return rejection(e.member + " denied " + rq + " (" + e.alias + ")")
	case "withdrawn":
		return rejection(rq + " was withdrawn (" + e.alias + ")")
	}
	return rejection(rq + " lapsed: " + q.holder + "'s assignment on " + alias(q.item) + " ended (" + e.alias + ")")
}

// takeWrapped refuses the approval of pending q when the assignment it
// names is done or dropped.
func (s *state) takeWrapped(q *takeReq) rejection {
	if old := s.asg[q.of]; old != nil && old.state == "live" && wrapped(old.status) {
		return rejection(q.holder + "'s assignment on " + alias(q.item) + " is " + old.status + "; nothing to take")
	}
	return ""
}

// handoffWrapped refuses who's accepting their pending assignments on item
// when one is a handoff of an assignment that is done or dropped.
func (s *state) handoffWrapped(item, who string) rejection {
	for _, r := range s.byItem[item] {
		if r.to != who || r.state != "pending" || r.handoffOf == "" {
			continue
		}
		if old := s.asg[r.handoffOf]; old != nil && old.state == "live" && wrapped(old.status) {
			return rejection(old.to + "'s assignment on " + alias(item) + " is " + old.status + "; nothing to accept")
		}
	}
	return ""
}

func (s *state) needRec(it *item, who string) (*rec, rejection) {
	if r := s.liveRec(it.id, who); r != nil {
		return r, ""
	}
	return nil, s.notAssignee(it, who)
}

// checkStatusOf judges item.status on another member's assignment (Decisions
// of the superior wrap-up): an org superior of who sets blocked, done (final,
// no review step), or dropped; the assigner, a peer included, only drops it.
// The record must be live (the fallback included), not pending, and not
// already wrapped up.
func (s *state) checkStatusOf(it *item, a, who, st string) rejection {
	if !contains(superiorSettable, st) {
		return "status on another member's assignment must be blocked, done or dropped"
	}
	rc, r := s.needRec(it, who)
	if r != "" {
		return r
	}
	if !s.below(a, who) {
		if rc.by != a {
			return rejection("only " + who + " or an org superior of " + who + " sets the status of " + who + "'s assignment")
		}
		if st != "dropped" {
			return rejection("the assigner (" + a + ") only drops " + who + "'s assignment; " + st + " is for an org superior of " + who)
		}
	}
	if wrapped(rc.status) {
		return rejection("assignment is " + rc.status + "; reopen it first")
	}
	return ""
}

// checkWrite judges a new write by the rules a replay never applies:
// validate runs it after check, so an event written before such a rule
// existed keeps folding as it did (no fold flag, no migration). The
// reference engine's store.dispatch runs the same rules (writeRefusal).
func (s *state) checkWrite(n *node) rejection {
	switch n.typ {
	case TypeItemAssign:
		return s.assignBelowConfirmed(n.member, n.p)
	case TypeItemCreate, TypeItemEdit:
		return s.startAfterDue(n.typ, n.p)
	}
	return ""
}

// startAfterDue refuses an item whose start would fall after its due: an
// item.create carrying both, or an item.edit setting either (the side it
// leaves out is the folded item's; a side set to null is cleared). A clear
// never refuses. Concurrent edits can still fold to such a pair, and every
// reader shows it as written, so this is a write-time rule only.
func (s *state) startAfterDue(typ string, p obj) rejection {
	val := func(f string, cur *string) string {
		if !p.has(f) {
			if cur == nil {
				return ""
			}
			return *cur
		}
		if p.null(f) {
			return ""
		}
		return jsString(p[f])
	}
	var start, due string
	if typ == TypeItemCreate {
		start, due = val("start", nil), val("due", nil)
	} else {
		if (!p.has("start") || p.null("start")) && (!p.has("due") || p.null("due")) {
			return ""
		}
		it := s.items[p.disp("item")]
		if it == nil {
			return ""
		}
		start, due = val("start", it.start), val("due", it.due)
	}
	if start == "" || due == "" || start <= due {
		return ""
	}
	return rejection("start " + start + " is after due " + due)
}

// assignBelowConfirmed refuses completion assignee on an item.assign that
// reaches below its writer a: a member below a, a rule rooted at a or below
// a, or mode all. a confirms the wrap-up of such work (its holder sends it
// to review). A topic keeps no completion and is left out.
func (s *state) assignBelowConfirmed(a string, p obj) rejection {
	if p.truthy("completion") && p["completion"] != "assignee" {
		return ""
	}
	if it := s.items[p.disp("item")]; it == nil || it.kind == "topic" {
		return ""
	}
	var low []string
	person := func(t string) {
		if t != a && s.below(a, t) {
			low = append(low, t)
		}
	}
	rule := func(root string) {
		if root == a || s.below(a, root) {
			low = append(low, "the rule rooted at "+root)
		}
	}
	switch {
	case !p.null("targets"):
		l, _ := p.list("targets")
		for _, x := range l {
			switch t := x.(type) {
			case string:
				person(t)
			case map[string]any:
				if root, ok := t["root"].(string); ok {
					rule(root)
				}
			}
		}
	case p["mode"] == "all":
		rule(a)
	default:
		for _, t := range p.strList("people") {
			person(t)
		}
	}
	if len(low) == 0 {
		return ""
	}
	return rejection("completion must be assigner for an assignment below " + a + " (" + strings.Join(low, ", ") + "): " + a + " confirms its wrap-up")
}
