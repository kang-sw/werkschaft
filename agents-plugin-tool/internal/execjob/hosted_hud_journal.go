package execjob

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
)

// The journal retains identities, never output or complete summaries. Either
// cap expiring a change invalidates the entire earlier cursor window.
const (
	hostedHUDJournalEntries = 8192
	hostedHUDJournalBytes   = 1 << 20
	hostedHUDReadAttempts   = 4
)

type hostedHUDOrigin uint8

const (
	hostedHUDAgentOrigin hostedHUDOrigin = iota
	hostedHUDUserOrigin
)

func (o hostedHUDOrigin) name() string {
	if o == hostedHUDUserOrigin {
		return OriginUser
	}
	return OriginAgent
}

type hostedHUDChange struct {
	seq       uint64
	id, owner string
	origin    hostedHUDOrigin
	removed   bool
}

func (c hostedHUDChange) bytes() int {
	// Keep the conservative identity charge, including the normalized origin,
	// even though the fixed backing array now stores that origin as a flag.
	return 96 + len(c.id) + len(c.owner) + len(c.origin.name())
}

type hostedHUDOwner struct {
	jobs              map[string]*hostedJob
	running, finished [2]int // agent, user
}

type hostedHUD struct {
	secret         [32]byte
	seq, floor     uint64
	journal        [hostedHUDJournalEntries]hostedHUDChange
	head, n, bytes int
	owners         map[string]*hostedHUDOwner
	active         map[string]*hostedJob
	running        map[string]int
	agentRunning   map[string]int
	userRunning    map[string]int
	domains        map[string]map[string]*hostedJob
	pendingOutput  map[string]*hostedJob
	remote         map[string]*hostedJob
	proofDirty     map[string]bool
	proofSeeded    bool
}

func (h *Hosted) initHUD() {
	h.hud.owners = map[string]*hostedHUDOwner{}
	h.hud.active = map[string]*hostedJob{}
	h.hud.running = map[string]int{}
	h.hud.agentRunning = map[string]int{}
	h.hud.userRunning = map[string]int{}
	h.hud.domains = map[string]map[string]*hostedJob{}
	h.hud.pendingOutput = map[string]*hostedJob{}
	h.hud.remote = map[string]*hostedJob{}
	h.hud.proofDirty = map[string]bool{}
}

func hudOriginIndex(origin string) int {
	if origin == OriginUser {
		return 1
	}
	return 0
}

func hudAdjustCount(counts map[string]int, owner string, delta int) {
	if owner == "" {
		return
	}
	counts[owner] += delta
	if counts[owner] == 0 {
		delete(counts, owner)
	}
}

// adjustOwnerLivenessLocked counts running jobs and first notice admissions.
// The latter keep the owner live without changing the HUD's job lists or totals.
func (h *Hosted) adjustOwnerLivenessLocked(owner, origin string, delta int) {
	hudAdjustCount(h.hud.running, owner, delta)
	if origin == OriginUser {
		hudAdjustCount(h.hud.userRunning, owner, delta)
	} else {
		hudAdjustCount(h.hud.agentRunning, owner, delta)
	}
}

// hudIndexLocked adjusts only the old/new owner and domain, including terminal
// domains so late fence attribution can still locate retained jobs.
func (h *Hosted) hudIndexLocked(j *hostedJob, s HostedSummary, delta int) {
	b := h.hud.owners[s.Owner]
	if b == nil {
		b = &hostedHUDOwner{jobs: map[string]*hostedJob{}}
		h.hud.owners[s.Owner] = b
	}
	origin := hudOriginIndex(s.Origin)
	if s.Terminal() {
		b.finished[origin] += delta
	} else {
		b.running[origin] += delta
		h.adjustOwnerLivenessLocked(s.Owner, s.Origin, delta)
	}
	if delta > 0 {
		b.jobs[s.ID] = j
		if !s.Terminal() {
			h.hud.active[s.ID] = j
		}
		if s.lockDomain != "" {
			if h.hud.domains[s.lockDomain] == nil {
				h.hud.domains[s.lockDomain] = map[string]*hostedJob{}
			}
			h.hud.domains[s.lockDomain][s.ID] = j
		}
	} else {
		delete(b.jobs, s.ID)
		delete(h.hud.active, s.ID)
		if len(b.jobs) == 0 {
			delete(h.hud.owners, s.Owner)
		}
		if s.lockDomain != "" {
			delete(h.hud.domains[s.lockDomain], s.ID)
			if len(h.hud.domains[s.lockDomain]) == 0 {
				delete(h.hud.domains, s.lockDomain)
			}
		}
	}
}

// Journal entries need identity only, not output counters or display argv.
func (h *Hosted) hudIdentityLocked(j *hostedJob) HostedSummary {
	origin := OriginAgent
	if j.origin == OriginUser {
		origin = OriginUser
	}
	return HostedSummary{ID: j.row.ID, Owner: j.row.Owner, Origin: origin, lockDomain: j.row.LockDomain}
}

func (h *Hosted) hudAppendLocked(s HostedSummary) {
	h.hudRecordLocked(s, false)
}

func (h *Hosted) hudRecordLocked(s HostedSummary, removed bool) {
	h.hud.seq++
	origin := hostedHUDAgentOrigin
	if s.Origin == OriginUser {
		origin = hostedHUDUserOrigin
	}
	c := hostedHUDChange{seq: h.hud.seq, id: s.ID, owner: s.Owner, origin: origin, removed: removed}
	for h.hud.n > 0 && (h.hud.n == hostedHUDJournalEntries || h.hud.bytes+c.bytes() > hostedHUDJournalBytes) {
		old := &h.hud.journal[h.hud.head]
		h.hud.floor = max(h.hud.floor, old.seq)
		h.hud.bytes -= old.bytes()
		*old = hostedHUDChange{}
		h.hud.head = (h.hud.head + 1) % hostedHUDJournalEntries
		h.hud.n--
	}
	if c.bytes() > hostedHUDJournalBytes {
		h.hud.floor = c.seq
		return
	}
	i := (h.hud.head + h.hud.n) % hostedHUDJournalEntries
	h.hud.journal[i] = c
	h.hud.n++
	h.hud.bytes += c.bytes()
}

// hudTouchLocked publishes visible mutations under the same lock as the row.
// Retired job pointers (late notice/save callbacks) cannot recreate an index.
func (h *Hosted) hudTouchLocked(j *hostedJob) bool {
	if h.jobs[j.row.ID] != j {
		return false
	}
	s := h.hudSummaryLocked(j)
	if j.hudSummary != nil && *j.hudSummary == s {
		return false
	}
	old := j.hudSummary
	if old == nil || old.Owner != s.Owner || old.Origin != s.Origin || old.Terminal() != s.Terminal() || old.lockDomain != s.lockDomain {
		if old != nil {
			h.hudIndexLocked(j, *old, -1)
		}
		h.hudIndexLocked(j, s, 1)
	}
	j.hudSummary = &s
	delete(h.hud.pendingOutput, s.ID)
	h.hudAppendLocked(s)
	if old == nil || old.Terminal() != s.Terminal() {
		h.hudProofChangedLocked(j)
	}
	return true
}

func (h *Hosted) hudRemoveLocked(j *hostedJob) {
	s := h.hudIdentityLocked(j)
	if j.hudSummary != nil {
		s = *j.hudSummary
		h.hudIndexLocked(j, s, -1)
		j.hudSummary = nil
	}
	delete(h.hud.pendingOutput, s.ID)
	if h.hud.remote[s.lockDomain] == j {
		delete(h.hud.remote, s.lockDomain)
		h.hudProofDirtyLocked(s.lockDomain)
	}
	h.hudRecordLocked(s, true)
}

func (h *Hosted) hudFlushOutputLocked() {
	for id, j := range h.hud.pendingOutput {
		h.hudTouchLocked(j)
		delete(h.hud.pendingOutput, id)
	}
}

func hudScopeBinding(scope HUDScope) [32]byte {
	owners := []string{}
	if scope.AgentTree {
		for owner, included := range scope.Owners {
			if included && owner != scope.Root {
				owners = append(owners, owner)
			}
		}
		sort.Strings(owners)
	}
	data, _ := json.Marshal(struct {
		Root         string
		Gen          uint64
		Tree         bool
		Presentation [32]byte
		Owners       []string
	}{scope.Root, scope.OpenGen, scope.AgentTree, scope.Presentation, owners})
	return sha256.Sum256(data)
}

func (h *Hosted) hudCursor(binding [32]byte, seq uint64) string {
	var data [72]byte
	binary.BigEndian.PutUint64(data[:8], seq)
	copy(data[8:40], binding[:])
	mac := hmac.New(sha256.New, h.hud.secret[:])
	mac.Write(data[:40])
	copy(data[40:], mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString(data[:])
}

func (h *Hosted) hudCursorSequence(cursor string, binding [32]byte) (uint64, bool) {
	if len(cursor) != 96 {
		return 0, false
	}
	data, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || len(data) != 72 || !hmac.Equal(data[8:40], binding[:]) {
		return 0, false
	}
	mac := hmac.New(sha256.New, h.hud.secret[:])
	mac.Write(data[:40])
	if !hmac.Equal(data[40:], mac.Sum(nil)) {
		return 0, false
	}
	return binary.BigEndian.Uint64(data[:8]), true
}

func hudScopeIncludes(scope HUDScope, owner, origin string) bool {
	if !scope.AgentTree {
		return owner == scope.Root
	}
	return origin != OriginUser && (owner == scope.Root || scope.Owners[owner])
}

// HUDChanges reads only indexed scope rows on reset and changed identities on
// ordinary reads. It never pages past omitted changes; transport byte overflow
// must retry with an empty cursor for an explicit, complete reset.
func (h *Hosted) HUDChanges(scope HUDScope, cursor string) (HUDDelta, error) {
	if h == nil || scope.Root == "" {
		return HUDDelta{}, ErrExecNotFound
	}
	binding := hudScopeBinding(scope)
	after, valid := h.hudCursorSequence(cursor, binding)
	for attempt := 0; attempt < hostedHUDReadAttempts; attempt++ {
		lockRevision, _ := h.reconcileHUDLocks()
		h.mu.Lock()
		h.hudFlushOutputLocked()
		seq := h.hud.seq
		delta := HUDDelta{Reset: !valid || after < h.hud.floor || after > seq}
		// Values retain any in-scope removal across later lifetimes of an ID.
		ids := map[string]bool{}
		addOwner := func(owner string) {
			b := h.hud.owners[owner]
			if b == nil {
				return
			}
			running, finished := b.running[0], b.finished[0]
			if !scope.AgentTree {
				running += b.running[1]
				finished += b.finished[1]
			}
			if owner == scope.Root {
				delta.SelfRunning += running
			} else {
				delta.DescendantRunning += running
			}
			delta.TotalFinished += finished
			if delta.Reset {
				for id, j := range b.jobs {
					if hudScopeIncludes(scope, owner, j.origin) {
						ids[id] = false
					}
				}
			}
		}
		addOwner(scope.Root)
		if scope.AgentTree {
			for owner, included := range scope.Owners {
				if included && owner != scope.Root {
					addOwner(owner)
				}
			}
		}
		if !delta.Reset && after != seq {
			for i := max(0, h.hud.n-int(seq-after)); i < h.hud.n; i++ {
				c := h.hud.journal[(h.hud.head+i)%hostedHUDJournalEntries]
				if c.seq > after && hudScopeIncludes(scope, c.owner, c.origin.name()) {
					ids[c.id] = ids[c.id] || c.removed
				}
			}
		}
		for id, removed := range ids {
			if removed {
				delta.Removed = append(delta.Removed, id)
			}
			j := h.jobs[id]
			if j != nil && hudScopeIncludes(scope, j.row.Owner, j.origin) {
				delta.Upserts = append(delta.Upserts, h.summaryLocked(j))
			} else if !delta.Reset && !removed {
				delta.Removed = append(delta.Removed, id)
			}
		}
		h.mu.Unlock()
		for i := range delta.Upserts {
			delta.Upserts[i] = h.summaryLockView(delta.Upserts[i])
		}
		// Rows, counts and seq were copied under one h.mu acquisition, after
		// flushing pending output. Later job/output changes stay after seq;
		// retrying them here would starve reads under unrelated output churn.
		// Cached lock fields are copied separately, so only that revision must
		// still agree with the one reconciled before the job snapshot.
		if source, ok := h.opts.Locks.(HUDLockSource); ok && source.HUDLockRevision() != lockRevision {
			continue
		}
		delta.Cursor = h.hudCursor(binding, seq)
		sortHostedSummaries(delta.Upserts)
		sort.Strings(delta.Removed)
		return delta, nil
	}
	return HUDDelta{}, errors.New("exec HUD changed during read; retry")
}
