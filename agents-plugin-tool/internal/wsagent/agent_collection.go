package wsagent

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

type CollectionMode string

const (
	CollectionTurnDone CollectionMode = "turn_done"
	CollectionAnyMail  CollectionMode = "any_mail"
)

// AgentCollection is the public receipt for a sealed group.
type AgentCollection struct {
	ID         string         `json:"id"`
	Mode       CollectionMode `json:"mode"`
	Members    []string       `json:"members"`
	TimeoutSec int            `json:"timeout_sec,omitempty"`
}

// Collection state belongs to collectionMu. Mail peeks use ready without
// acquiring any Runner lock, including while they hold the mailbox lock.
type spawnCollection struct {
	r             *Runner
	id            string
	parent        ParentRef
	mode          CollectionMode
	timeoutSec    int
	deadline      time.Time
	timer         *time.Timer
	sealed        bool
	ready         atomic.Bool
	releasedAt    atomic.Pointer[time.Time]
	wakeMailbox   func()
	timeoutNotice string
	members       []*collectionMember
	mail          map[*CollectionMailHold]struct{}
	reports       map[collectionReport]string
}

type collectionMember struct {
	group      *spawnCollection
	id, key    string
	terminal   bool
	noticed    bool
	mailed     bool
	leadReport *CollectionMailHold
}

type collectionReport struct {
	child, id string
}

func (m *collectionMember) satisfied() bool {
	return m.terminal && m.noticed || m.group.mode == CollectionAnyMail && m.mailed
}

func (r *Runner) newSpawnCollection(parent ParentRef, mode CollectionMode, seconds int) *spawnCollection {
	g := &spawnCollection{
		r: r, id: newReportID(), parent: parent, mode: mode, timeoutSec: seconds,
		mail: make(map[*CollectionMailHold]struct{}), reports: make(map[collectionReport]string),
		wakeMailbox: wswake.Mailbox.Wake,
	}
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	if r.collections == nil {
		r.collections = make(map[string]*spawnCollection)
	}
	r.collections[g.id] = g
	return g
}

func (m *collectionMember) enroll(rec Record) {
	r := m.group.r
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	if r.collections[m.group.id] != m.group {
		return
	}
	m.id, m.key = rec.ReplyID, rec.WSKey
	if r.collectionMembers == nil {
		r.collectionMembers = make(map[string]*collectionMember)
	}
	r.collectionMembers[m.id] = m
	m.group.members = append(m.group.members, m)
}

func (m *collectionMember) discard() {
	r, g := m.group.r, m.group
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	if m.id == "" {
		return
	}
	delete(r.collectionMembers, m.id)
	g.members = slices.DeleteFunc(g.members, func(member *collectionMember) bool { return member == m })
	for key := range g.reports {
		if key.child == m.id {
			delete(g.reports, key)
			delete(r.collectionReports, key)
		}
	}
	for tag := range g.mail {
		if tag.member == m {
			delete(g.mail, tag)
			tag.discarded.Store(true)
		}
	}
}

func (g *spawnCollection) seal() *AgentCollection {
	r := g.r
	r.collectionMu.Lock()
	if r.collections[g.id] != g {
		r.collectionMu.Unlock()
		return nil
	}
	g.sealed = true
	if len(g.members) == 0 {
		r.removeCollectionLocked(g)
		r.collectionMu.Unlock()
		return nil
	}
	res := &AgentCollection{ID: g.id, Mode: g.mode, TimeoutSec: g.timeoutSec}
	for _, member := range g.members {
		res.Members = append(res.Members, member.id)
	}
	if g.timeoutSec > 0 {
		d := time.Duration(g.timeoutSec) * time.Second
		g.deadline = r.opts.Now().Add(d)
		g.timer = time.AfterFunc(d, g.expire)
	}
	release := r.collectionSatisfiedLocked(g)
	r.collectionMu.Unlock()
	if release {
		r.wakeCollection(g)
	}
	return res
}

func (g *spawnCollection) expire() {
	_ = g.r.releaseCollection(AgentCaller{Parent: g.parent}, g.id, g.timeoutSec > 0)
}

func (r *Runner) AgentCollectionRelease(caller AgentCaller, id string) error {
	return r.releaseCollection(caller, id, false)
}

func (r *Runner) releaseCollection(caller AgentCaller, id string, timedOut bool) error {
	r.collectionMu.Lock()
	g := r.collections[id]
	if g == nil || g.parent != caller.Parent || !g.sealed {
		r.collectionMu.Unlock()
		return &requestError{status: http.StatusNotFound, msg: "agent.collection_release: collection not found"}
	}
	if timedOut {
		if outstanding := g.outstandingMembersLocked(); len(outstanding) > 0 {
			g.timeoutNotice = collectionTimeoutNoticeText(g, outstanding)
		}
	}
	r.removeCollectionLocked(g)
	r.collectionMu.Unlock()
	r.wakeCollection(g)
	return nil
}

func (g *spawnCollection) outstandingMembersLocked() []string {
	var ids []string
	for _, m := range g.members {
		if !m.satisfied() {
			ids = append(ids, m.id)
		}
	}
	return ids
}

func collectionTimeoutNoticeText(g *spawnCollection, outstanding []string) string {
	formatted := make([]string, len(outstanding))
	for i, id := range outstanding {
		formatted[i] = AgentAddress(id)
	}
	return fmt.Sprintf("[agent collection %s] timeout_sec (%ds) elapsed before all members reported; released held entries. Outstanding unreported members: %s. Running members were not cancelled and any later reports will still be delivered.",
		g.id, g.timeoutSec, strings.Join(formatted, ", "))
}

// A release removes ownership exactly once and freezes the dispatch batch.
func (r *Runner) removeCollectionLocked(g *spawnCollection) {
	delete(r.collections, g.id)
	for _, m := range g.members {
		delete(r.collectionMembers, m.id)
	}
	if g.timer != nil {
		g.timer.Stop()
	}
}

func (r *Runner) collectionSatisfiedLocked(g *spawnCollection) bool {
	if !g.sealed {
		return false
	}
	for _, m := range g.members {
		if !m.satisfied() {
			return false
		}
	}
	r.removeCollectionLocked(g)
	return true
}

func (r *Runner) stopCollections() {
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	for _, g := range r.collections {
		r.removeCollectionLocked(g)
		g.markReady()
		g.mail, g.members, g.reports = nil, nil, nil
	}
	clear(r.collectionReports)
}

// collectionTarget holds every turn while this member remains enrolled.
func (c *conv) collectionTarget() *collectionMember {
	r := c.r
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	member := r.collectionMembers[c.rec.ReplyID]
	if member != nil {
		return member
	}
	return nil
}

func (m *collectionMember) terminalTurn() {
	m.change(func() { m.terminal = true })
}

func (m *collectionMember) noReport() {
	m.change(func() { m.noticed = true })
}

func (m *collectionMember) change(f func()) bool {
	if m == nil {
		return false
	}
	g, r := m.group, m.group.r
	r.collectionMu.Lock()
	if r.collections[g.id] != g {
		r.collectionMu.Unlock()
		return false
	}
	f()
	release := r.collectionSatisfiedLocked(g)
	r.collectionMu.Unlock()
	if release {
		r.wakeCollection(g)
	}
	return true
}

func (c *conv) collectionClosed() {
	r := c.r
	r.collectionMu.Lock()
	member := r.collectionMembers[c.rec.ReplyID]
	r.collectionMu.Unlock()
	member.change(func() {
		member.terminal, member.noticed = true, true
	})
}

// CollectionMailHold attaches authenticated provenance to one mailbox
// queue slot. The group releases every slot with one readiness change.
type CollectionMailHold struct {
	member    *collectionMember
	reportID  string
	captured  atomic.Bool
	posting   atomic.Bool
	discarded atomic.Bool
}

func (h *CollectionMailHold) Captured() bool {
	return h != nil && h.captured.Load()
}

// BeginPost deduplicates the live lead callback before it appends.
func (h *CollectionMailHold) BeginPost() bool {
	return h == nil || h.posting.CompareAndSwap(false, true)
}

func (h *CollectionMailHold) PostFailed() {
	if h != nil {
		if !h.Captured() {
			h.posting.Store(false)
			h.member.noReport()
		}
	}
}

func (h *CollectionMailHold) Held() bool {
	return h != nil && !h.discarded.Load() && !h.member.group.ready.Load()
}

func (h *CollectionMailHold) HoldGroup() string {
	if h.discarded.Load() {
		return ""
	}
	return h.member.group.id
}

func (h *CollectionMailHold) Enqueued() {
	m, g, r := h.member, h.member.group, h.member.group.r
	r.collectionMu.Lock()
	if r.collectionMembers[m.id] != m {
		h.discarded.Store(true)
		r.collectionMu.Unlock()
		return
	}
	h.captured.Store(true)
	g.mail[h] = struct{}{}
	if h.reportID != "" {
		m.noticed = true
	}
	m.mailed = true
	release := r.collectionSatisfiedLocked(g)
	r.collectionMu.Unlock()
	if release {
		r.wakeCollection(g)
	}
}

func (h *CollectionMailHold) Removed() {
	m := h.member
	m.group.r.collectionMu.Lock()
	defer m.group.r.collectionMu.Unlock()
	if m.group.r.collections[m.group.id] == m.group {
		delete(m.group.mail, h)
	}
}

// CollectionMail authenticates the sender by the key installed during spawn,
// and accepts only the collecting parent as the recipient.
func (r *Runner) CollectionMail(senderKey, recipient string) *CollectionMailHold {
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	m := r.collectionMembers[wsmailbox.ReplyID(senderKey)]
	if m == nil || m.key != senderKey || m.group.parent.ReplyID != recipient {
		return nil
	}
	return &CollectionMailHold{member: m}
}

// continuingCollectionTurn keeps a held member enrolled across successor
// inputs. The successor owns its final report, including failure; close and
// collection timeout remain independent escape paths. No runner/child locks
// are taken while collectionMu is held.
func (c *conv) continuingCollectionTurn() bool {
	return c.heldRes != nil && c.heldRes.collectionMember != nil &&
		c.collectionTarget() == c.heldRes.collectionMember
}

func (c *conv) discardCollectionTurn() {
	if c.heldRes != nil && !c.continuingCollectionTurn() {
		c.heldRes.collectionMember.noReport()
	}
}

func (rep TurnReport) CollectionHold() *CollectionMailHold { return rep.collectionHold }

func (c *conv) collectionLeadReport(rep TurnReport, reportID string) {
	m := rep.Result.collectionMember
	if m != nil && m.group.parent == rep.Parent {
		c.r.collectionMu.Lock()
		if m.leadReport == nil || m.leadReport.reportID != reportID {
			m.leadReport = &CollectionMailHold{member: m, reportID: reportID}
		}
		rep.collectionHold = m.leadReport
		c.r.collectionMu.Unlock()
	}
	if report := c.r.opts.Report; report != nil {
		report(rep)
		if rep.collectionHold != nil {
			return
		}
	}
	m.noReport()
}

// CollectionRestoreState returns the live groups owned by this parent.
func (r *Runner) CollectionRestoreState(replyID string) string {
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	var groups []*spawnCollection
	for _, g := range r.collections {
		if g.parent.ReplyID == replyID {
			groups = append(groups, g)
		}
	}
	slices.SortFunc(groups, func(a, b *spawnCollection) int { return strings.Compare(a.id, b.id) })
	if len(groups) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Active agent collections\n")
	for _, g := range groups {
		fmt.Fprintf(&b, "- %s, mode %s, %d held entries", g.id, g.mode, len(g.mail)+len(g.reports))
		if !g.deadline.IsZero() {
			fmt.Fprintf(&b, ", deadline %s", g.deadline.UTC().Format(time.RFC3339))
		}
		b.WriteByte('\n')
		for _, m := range g.members {
			state := "pending"
			if m.satisfied() {
				state = "satisfied"
			} else if m.terminal {
				state = "terminal, pending report"
			}
			fmt.Fprintf(&b, "  - %s: %s\n", m.id, state)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (r *Runner) wakeCollection(g *spawnCollection) {
	if len(g.reports) > 0 || (g.timeoutNotice != "" && g.parent.Kind == ParentConversation) {
		r.deliverCollectionLater(g)
		return
	}
	g.markReady()
	if len(g.mail) > 0 {
		g.wakeMailbox()
	}
	if g.timeoutNotice != "" && g.parent.Kind == ParentLead {
		r.deliverLeadTimeoutNotice(g)
	}
	g.mail, g.members = nil, nil
}

func (r *Runner) deliverLeadTimeoutNotice(g *spawnCollection) {
	switch {
	case r.opts.SupervisorAlert != nil:
		r.opts.SupervisorAlert(g.parent, g.timeoutNotice)
		if len(g.mail) == 0 {
			g.wakeMailbox()
		}
	case r.opts.Report != nil:
		r.opts.Report(TurnReport{Parent: g.parent, Text: g.timeoutNotice})
		if len(g.mail) == 0 {
			g.wakeMailbox()
		}
	case len(g.mail) == 0:
		g.wakeMailbox()
	}
}

// Publish the release clock before readiness so sweep readers see both together.
func (g *spawnCollection) markReady() bool {
	now := g.r.opts.Now()
	g.releasedAt.CompareAndSwap(nil, &now)
	return g.ready.Swap(true)
}

func (h *CollectionMailHold) ReleasedAt() time.Time {
	if h == nil {
		return time.Time{}
	}
	if at := h.member.group.releasedAt.Load(); at != nil {
		return *at
	}
	return time.Time{}
}
