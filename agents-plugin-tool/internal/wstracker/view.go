package wstracker

import (
	"encoding/json"
	"time"
)

// View is the derived view state of one viewer clone: everything a page
// shows, as plain JSON. Its encoding is the mockup README "View state"
// shape with the same field names, except store, sync, and clones, which
// the caller fills from the wsledger sync report. Lists hold ids into the
// maps.
type View struct {
	Viewer        Viewer                 `json:"viewer"`
	Priority      PriorityLevels         `json:"priority"`
	Attachments   AttachmentLimit        `json:"attachments"`
	Labels        []LabelView            `json:"labels"` // the live label list, in add order
	Orgs          []OrgView              `json:"orgs"`   // live orgs and tombstones, in creation order
	Members       map[string]MemberView  `json:"members"`
	Admins        []string               `json:"admins"`
	RolesProblems []string               `json:"rolesProblems"`
	Items         map[string]ItemView    `json:"items"`
	ItemOrder     []string               `json:"itemOrder"`
	Assignments   map[string]Assignment  `json:"assignments"`
	Requests      map[string]RequestView `json:"requests"` // take requests
	Rules         map[string]RuleView    `json:"rules"`
	Comments      map[string]CommentView `json:"comments"`
	Events        []EventView            `json:"events"`
	Notices       []Notice               `json:"notices"`
	My            My                     `json:"my"`
	// Stats.Commits is left 0: an event carries no commit identity, so the
	// caller fills it.
	Stats Stats          `json:"stats"`
	Heads map[string]int `json:"heads"`
	Now   string         `json:"now"`
}

type Viewer struct {
	Member    string         `json:"member"`
	Stream    string         `json:"stream"`
	Name      string         `json:"name"` // the display name derived from the profile
	Profile   *Profile       `json:"profile"`
	Admin     bool           `json:"admin"`
	Lead      *string        `json:"lead"`
	Followers []string       `json:"followers"`
	Reach     map[string]int `json:"reach"`
	IsMember  bool           `json:"isMember"`
}

// LabelView is one live entry of the store's label list; ID is its
// roles.add_label event's id, which items carry.
type LabelView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// OrgView is one first-class org. Head is empty while vacant; Removed names
// the roles.org_remove event for a tombstone.
type OrgView struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Head    string  `json:"head"`
	Removed *string `json:"removed"`
}

type PriorityLevels struct {
	Names   []string `json:"names"`
	Default int      `json:"default"`
}

// AttachmentLimit is the store's attachments.max_bytes setting. MaxBytes is
// a float64 because the reference engine accepts any positive integer
// number, including one beyond the int range.
type AttachmentLimit struct {
	MaxBytes float64 `json:"max_bytes"`
}

// AttachmentView is the metadata of one attachment; OID is the content's
// sha256.
type AttachmentView struct {
	OID  string  `json:"oid"`
	Name string  `json:"name"`
	Size float64 `json:"size"` // a byte count; float64 as in AttachmentLimit
	Mime string  `json:"mime"`
}

type MemberView struct {
	ID       string       `json:"id"`
	Name     string       `json:"name"` // the display name derived from the profile
	Profile  Profile      `json:"profile"`
	Avatar   string       `json:"avatar"`
	Leads    []string     `json:"leads"`
	Keys     []string     `json:"keys"`
	Revoked  []RevokedKey `json:"revoked"`
	Removed  *string      `json:"removed"`
	Joined   *string      `json:"joined"`
	Admin    bool         `json:"admin"`
	Children []string     `json:"children"`
	Depth    *int         `json:"depth"`
	Role     string       `json:"role"`
}

type RevokedKey struct {
	Key string `json:"key"`
	By  string `json:"by"`
}

// Ref names an event and its write time.
type Ref struct {
	ID string `json:"id"`
	TS string `json:"ts"`
}

type ItemView struct {
	ID    string `json:"id"`
	Alias string `json:"alias"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// BodyRev is the body revision: the ids of the body write heads (the
	// item.create while no edit has written the body), in fold order. An
	// editor sends the revision it loaded back as item.edit's base.
	BodyRev       []string `json:"bodyRev"`
	Project       string   `json:"project"`
	Labels        []string `json:"labels"` // live label ids, in the order written
	Due           *string  `json:"due"`
	Start         *string  `json:"start,omitempty"`
	Priority      int      `json:"priority"`
	PriorityLevel int      `json:"priorityLevel"`
	PriorityName  string   `json:"priorityName"`
	Parent        *string  `json:"parent"`
	Children      []string `json:"children"`
	Author        string   `json:"author"`
	TS            string   `json:"ts"`
	Hidden        bool     `json:"hidden"`
	CanUnhide     bool     `json:"canUnhide,omitempty"`
	Edited        *Ref     `json:"edited"`
	Status        *string  `json:"status"` // nil for topics
	Counted       bool     `json:"counted"`
	Rollup        Rollup   `json:"rollup"`
	LastActivity  string   `json:"lastActivity"`
	Started       *string  `json:"started"`
	Assignments   []string `json:"assignments"`
	Pending       []string `json:"pending"`
	Thread        []string `json:"thread"`
	Concurrent    int      `json:"concurrent"`
	Depth         int      `json:"depth"`
	Chain         []string `json:"chain"`
	// Mentions, Attachments, and Refs follow the shown body write.
	Mentions    []string         `json:"mentions"`
	Attachments []AttachmentView `json:"attachments"`
	Refs        []string         `json:"refs"`
	// Backrefs are the shown items, then the shown comments on shown items,
	// that reference this item, in fold order; its own thread is excluded.
	Backrefs []string `json:"backrefs"`
	// Open is the item's opening while it is open; Claimable reports that
	// the viewer may claim it now (in its scope, not its fallback holder, the
	// item not hidden). Requests are its take requests, in fold order.
	Open      *OpenView `json:"open"`
	Claimable bool      `json:"claimable"`
	Requests  []string  `json:"requests"`
	// CC are the CC'd members who are not removed, in the order they came
	// to be CC'd. CCSources distinguishes personal and org provenance; OrgCC
	// keeps each active org registration and everyone it added; CCExcluded
	// lists live members excluded from org CC by personal uncc.
	CC         []string                `json:"cc"`
	CCSources  map[string]CCSourceView `json:"ccSources"`
	OrgCC      []OrgCCView             `json:"orgCC"`
	CCExcluded []string                `json:"ccExcluded,omitempty"`
}

type CCSourceView struct {
	Personal bool     `json:"personal"`
	Orgs     []string `json:"orgs"`
}

type OrgCCView struct {
	Org   string   `json:"org"`
	Added []string `json:"added"`
}

// OpenView is an open item's opening: the item.open event, its writer, and
// its scope (team: the opener's org subtree; store: every member).
type OpenView struct {
	ID    string `json:"id"`
	By    string `json:"by"`
	Scope string `json:"scope"`
	TS    string `json:"ts"`
}

// RequestView is a take request: By asks for the live assignment
// Assignment that Assignee holds. State is pending, approved, denied,
// withdrawn, or lapsed (the assignment ended first); Ended is the event
// that ended it. Assignment is nil when the request named nothing live.
type RequestView struct {
	ID         string  `json:"id"`
	Item       string  `json:"item"`
	By         string  `json:"by"`
	Assignee   string  `json:"assignee"`
	Assignment *string `json:"assignment"`
	State      string  `json:"state"`
	Note       *string `json:"note"`
	AnswerNote *string `json:"answerNote"`
	TS         string  `json:"ts"`
	Ended      *Ended  `json:"ended"`
}

type Rollup struct {
	Total   int            `json:"total"`
	Counts  map[string]int `json:"counts"`
	Blocked []string       `json:"blocked"`
}

type Ended struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	TS   string `json:"ts"`
	By   string `json:"by"`
}

type Assignment struct {
	ID           string   `json:"id"`
	Item         string   `json:"item"`
	To           string   `json:"to"`
	By           string   `json:"by"`
	Sender       string   `json:"sender"`
	Completion   string   `json:"completion"`
	State        string   `json:"state"`
	Forced       bool     `json:"forced"`
	Status       string   `json:"status"`
	Note         *string  `json:"note"`
	NoteBy       *string  `json:"noteBy"`
	Via          string   `json:"via"`
	TS           string   `json:"ts"`
	Inherited    bool     `json:"inherited"`
	RuleLevels   *float64 `json:"ruleLevels"`
	Rule         *string  `json:"rule"`        // the rule that made it, or the rule a request asks for
	RuleRequest  bool     `json:"ruleRequest"` // the request a rule rooted outside reach sends its root
	Fallback     bool     `json:"fallback"`    // derived: the task's creator (or an admin) holds what nobody else does
	HandoffOf    *string  `json:"handoffOf"`
	HandoffFrom  *string  `json:"handoffFrom"`
	HandoffNote  *string  `json:"handoffNote"`
	AnswerNote   *string  `json:"answerNote"`
	Restored     *Ref     `json:"restored"`
	Restores     *string  `json:"restores"`
	Accepted     *Ref     `json:"accepted"`
	LeadAtAccept *string  `json:"leadAtAccept"`
	Ended        *Ended   `json:"ended"`
	Depth        *int     `json:"depth"`
	StatusOrigin *string  `json:"statusOrigin"`
	StatusBy     *string  `json:"statusBy"`
	LastUpdate   string   `json:"lastUpdate"`
	Stale        bool     `json:"stale"`

	lastUpdate time.Time
}

// RuleView is an assignment rule (490)-(492). Levels nil is the whole
// subtree; State is live, pending (Request is open), or ended.
type RuleView struct {
	ID          string   `json:"id"`
	Item        string   `json:"item"`
	Via         string   `json:"via"`
	By          string   `json:"by"`
	Root        string   `json:"root"`
	AssignRoot  string   `json:"assignRoot"`
	Org         *string  `json:"org"`
	IncludeRoot bool     `json:"includeRoot"`
	Levels      *float64 `json:"levels"`
	Completion  string   `json:"completion"`
	State       string   `json:"state"`
	Request     *string  `json:"request"`
	Ended       *string  `json:"ended"`
	TS          string   `json:"ts"`
}

type CommentView struct {
	ID        string  `json:"id"`
	Item      string  `json:"item"`
	Author    string  `json:"author"`
	Body      string  `json:"body"`
	ReplyTo   *string `json:"reply_to"`
	TS        string  `json:"ts"`
	Edited    *Ref    `json:"edited"`
	Hidden    *string `json:"hidden"` // the comment.hide event id
	CanUnhide bool    `json:"canUnhide,omitempty"`
	// Mentions, Attachments, and Refs follow the shown text write.
	Mentions    []string         `json:"mentions"`
	Attachments []AttachmentView `json:"attachments"`
	Refs        []string         `json:"refs"`
}

type Marker struct {
	Kind        string  `json:"kind"`
	Field       string  `json:"field"`
	Other       string  `json:"other"`
	OtherMember *string `json:"otherMember"`
	Winner      string  `json:"winner"`
	Mine        *string `json:"mine"`
	Theirs      *string `json:"theirs"`
}

type Superseded struct {
	Field string `json:"field"`
	By    string `json:"by"`
	Why   string `json:"why"` // later | human
}

type EventView struct {
	ID           string          `json:"id"`
	Alias        string          `json:"alias"`
	Stream       string          `json:"stream"`
	Member       string          `json:"member"`
	Seq          int             `json:"seq"`
	TS           string          `json:"ts"`
	Type         string          `json:"type"`
	Origin       string          `json:"origin"`
	Payload      json.RawMessage `json:"payload"`
	Status       string          `json:"status"` // applied | flagged | waiting
	Reason       *string         `json:"reason"`
	Ignored      bool            `json:"ignored"`
	Markers      []Marker        `json:"markers"`
	Superseded   []Superseded    `json:"superseded"`
	Thread       *string         `json:"thread"`
	ParentThread *string         `json:"parentThread"`
}

// Notice is a derived notice (285): accepted, handoff, done, blocked,
// declined, returned. Key is "acc:", "ho:", "dec:", or "ret:" plus the
// assignment id; a done or blocked key is "w:<assignment>:<status>:<ts>", so
// a later write of the same status is a new notice.
type Notice struct {
	Key        string
	Kind       string
	Assignment string
	Item       string
	To         string
	By         string
	Sender     string
	TS         string
	State      string
	// From is set on handoff, declined, and returned notices; the answer
	// fields only on declined and returned ones.
	From     *string
	HasFrom  bool
	Answered bool
	EndedBy  string
	Note     *string
	Restores *string
}

func (n Notice) MarshalJSON() ([]byte, error) {
	m := map[string]any{"key": n.Key, "kind": n.Kind, "assignment": n.Assignment, "item": n.Item, "to": n.To,
		"by": n.By, "sender": n.Sender, "ts": n.TS, "state": n.State}
	if n.HasFrom {
		m["from"] = n.From
	}
	if n.Answered {
		m["endedBy"], m["note"], m["restores"] = n.EndedBy, n.Note, n.Restores
	}
	return json.Marshal(m)
}

type My struct {
	Assignments []string `json:"assignments"`
	Today       Today    `json:"today"`
	Received    Received `json:"received"`
	Given       []string `json:"given"`
	Created     []string `json:"created"`
	Team        []Team   `json:"team"`
	Requests    MyReqs   `json:"requests"`
	Badge       []string `json:"badge"`
	Related     Related  `json:"related"`
	// CCNotices are the changes on the items in Related.CC (and on CC'd
	// items that closed) written after the viewer was CC'd, in fold order.
	// They are not in Badge.
	CCNotices []CCNotice `json:"ccNotices"`
}

// Related is the "related to me" scope. Both lists leave out hidden items,
// done and dropped items, and items the viewer created or holds a live or pending
// assignment on. CC: the items the viewer is CC'd on, the latest CC add
// first. Mentioned: the other items whose shown body or a shown comment
// (not the viewer's own) mentions the viewer, the newest mention first; a
// body mention dates from the body write the item's mentions come from, a
// comment mention from the write that set the comment's shown text. Closed: the
// done or dropped items either list would hold, in fold order.
type Related struct {
	CC        []string `json:"cc"`
	Mentioned []string `json:"mentioned"`
	Closed    []string `json:"closed"`
}

// CCNotice is a change on an item the viewer is CC'd on: a status write
// (item.status, item.close, item.confirm, item.reject, item.reopen) or a
// comment (comment.add). Key is "cc:" plus Event. To is the assignee the
// status write names, an org superior's item.status included (nil for a
// comment); Status is item.status's status.
// None is made for the viewer's own events, for an item the viewer created
// or holds, or for a comment that mentions the viewer or replies to the
// viewer's comment, which notify on their own.
type CCNotice struct {
	Key    string  `json:"key"`
	Type   string  `json:"type"`
	Item   string  `json:"item"`
	Event  string  `json:"event"`
	By     string  `json:"by"`
	To     *string `json:"to"`
	Status *string `json:"status"`
	TS     string  `json:"ts"`
}

// MyReqs are the pending take requests on shown items, in fold order:
// Incoming, those the viewer may answer (the named assignment's holder or the
// item's creator) and did not file; Outgoing, those the viewer filed.
type MyReqs struct {
	Incoming []string `json:"incoming"`
	Outgoing []string `json:"outgoing"`
}

type Today struct {
	Work     []string `json:"work"`
	Pending  []string `json:"pending"`
	Confirms []string `json:"confirms"`
}

type Received struct {
	Pending  []string `json:"pending"`
	Answered []string `json:"answered"`
	Sent     []string `json:"sent"`
}

// Team is one member's row of the team roll-up (613 a): a member of the
// viewer's subtree, Depth from the viewer, or, for an admin viewer, a member
// outside it (Outside, Depth from the org-tree root, a root being 0).
// Counts are the member's live assignments per status, a creator-fallback
// holding left out (262 a); Load is those at a teamLoad status; Stale and
// Overdue (the item's due date passed) are subsets of Load; Fallback is the
// live fallback holdings not done. Topic holdings are in no list or count.
type Team struct {
	ID       string         `json:"id"`
	Depth    int            `json:"depth"`
	Outside  bool           `json:"outside"`
	Open     []string       `json:"open"`
	Pending  []string       `json:"pending"`
	Waiting  []string       `json:"waiting"`
	Counts   map[string]int `json:"counts"`
	Load     int            `json:"load"`
	Stale    int            `json:"stale"`
	Overdue  int            `json:"overdue"`
	Fallback int            `json:"fallback"`
	Last     *string        `json:"last"`
}

type Stats struct {
	Events     int `json:"events"`
	Commits    int `json:"commits"`
	Flagged    int `json:"flagged"`
	Concurrent int `json:"concurrent"`
}
