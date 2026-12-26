package wsagent

import (
	"fmt"
	"net/http"
	"sort"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// Kinds of an affected session in the harness update views. A holder or
// shard listed by the holderhub layer shares a runner session's reply ID
// and is deduplicated by it.
const (
	HarnessUpdateKindLead      = "lead"
	HarnessUpdateKindWorker    = "worker"
	HarnessUpdateKindCompanion = "companion"
	HarnessUpdateKindSession   = "session"
)

// ErrHarnessSessionMismatch refuses a pause whose session no longer runs
// the named harness (a harness switch landed after the listing).
var ErrHarnessSessionMismatch = &requestError{status: http.StatusConflict, msg: "harness_session_mismatch"}

// HarnessUpdateDir is the runner state directory, where the harness update
// check keeps its cache beside harness-versions.jsonl.
func (r *Runner) HarnessUpdateDir() string { return r.opts.Dir }

// HarnessUpdateSessions lists the open conversations whose live backend
// process runs harness name, oldest first. It is a read-only snapshot for
// dry runs: it never opens, unparks, starts, stops or persists anything.
// Companion-managed conversations are included because their process holds
// the same binary.
func (r *Runner) HarnessUpdateSessions(name string) []wsdashboard.HarnessUpdateSession {
	out := []wsdashboard.HarnessUpdateSession{}
	if name == "" {
		return out
	}
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()
	created := map[string]string{}
	for _, c := range convs {
		if c.silent != nil {
			continue
		}
		c.mu.Lock()
		rec, live := c.rec, c.proc != nil && !c.closed && !c.closedMirror.Load()
		c.mu.Unlock()
		if !live || rec.Backend != name || rec.ReplyID == "" {
			continue
		}
		title := rec.Label
		if title == "" {
			title = rec.ReplyID
		}
		out = append(out, wsdashboard.HarnessUpdateSession{ID: rec.ReplyID, Title: title, Kind: r.harnessUpdateKind(rec)})
		created[rec.ReplyID] = rec.CreatedAt
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := created[out[i].ID], created[out[j].ID]; a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (r *Runner) harnessUpdateKind(rec Record) string {
	switch {
	case rec.CompanionRole != "":
		return HarnessUpdateKindCompanion
	case r.isChildRecord(rec):
		return HarnessUpdateKindWorker
	case rec.Lead:
		return HarnessUpdateKindLead
	default:
		return HarnessUpdateKindSession
	}
}

// PauseHarnessSession ends conversation id's backend process exactly as
// Stop does (held messages stay held; the next message or mail resumes the
// backend session), after rechecking in the conversation's loop that the
// process still runs harness name. It never closes the conversation, never
// cascades to its children (whatever their harness), and never opens,
// unparks or wakes a conversation that is not resident: one with no
// resident loop has no process to pause and answers nil. A holder-backed
// process stops its holder through the ordinary stop path; holders and
// shard hosts no runner conversation owns are the holderhub layer's.
func (r *Runner) PauseHarnessSession(name, id string) error {
	c := r.resident(id)
	if c == nil {
		return nil
	}
	var err error
	if !c.do(func() {
		if c.closedMirror.Load() || c.proc == nil {
			return
		}
		if c.rec.Backend != name {
			err = ErrHarnessSessionMismatch
			return
		}
		if c.boardRoute.Load() != nil {
			err = ErrConversationBusy
			return
		}
		c.requestStop("")
		if c.proc != nil {
			err = fmt.Errorf("pause %s: process still running: %s", id, c.lastErr)
		}
	}) {
		// The loop ended (closed, parked out, or never looping): no
		// process of this conversation is left to pause.
		return nil
	}
	return err
}
