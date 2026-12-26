package wsagent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func childAdmissionScope(dir string) string {
	if dir == "" {
		return ""
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(root))
	return fmt.Sprintf("child-%x", sum[:12])
}

// The ring remains authoritative across crashes and retry overflow. Only
// checkpointed keys enter this set, never envelopes or uncommitted intents.
const childMailRetryLimit = 256

type childMailCleanup struct {
	mu      sync.Mutex
	pending map[string]struct{}
}

func (q *childMailCleanup) add(keys []string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		q.pending = make(map[string]struct{})
	}
	for _, key := range keys {
		if len(q.pending) == childMailRetryLimit {
			break
		}
		q.pending[key] = struct{}{}
	}
}

// The park sweeper is the sole consumer. Detach before the append so new
// failures land in the next batch, even when this batch also needs a retry.
func (r *Runner) flushChildMailCleanup() {
	q := &r.childMailRetry
	q.mu.Lock()
	batch := q.pending
	q.pending = nil
	q.mu.Unlock()
	if len(batch) != 0 {
		r.finalizeChildMails(slices.Collect(maps.Keys(batch)))
	}
}

// reconcileChildAdmissions runs once under startup ownership. Subtract live
// intents from our candidates so temporary space scales with the witnesses.
// An incomplete inventory cannot prove even one candidate safe to delete.
func (r *Runner) reconcileChildAdmissions(all []Record, privateLoaded bool) {
	if r.opts.ChildMailStore == nil || r.childMailScope == "" || r.childMailScope != childAdmissionScope(r.opts.Dir) {
		return
	}
	if r.meta != nil {
		if r.metaSnap == nil || r.metaSnap.Records == nil {
			return
		}
		for _, issue := range r.metaSnap.ImportIssues {
			if issue.Store == wsmeta.StoreAgentRecord {
				return
			}
		}
	}
	keys, err := r.opts.ChildMailStore().ChildAdmissions()
	if err != nil {
		r.logf("child mail admissions: %v\n", err)
		return
	}
	stale := make(map[string]struct{})
	for _, key := range keys {
		if strings.HasPrefix(key, r.childMailScope) {
			stale[key] = struct{}{}
		}
	}
	if len(stale) == 0 || (!privateLoaded && !r.noPrivateChildRecords()) {
		return
	}
	for i := range all {
		if len(stale) == 0 {
			return
		}
		rec := &all[i]
		if rec.SchemaVersion < 0 || rec.SchemaVersion > recordSchemaVersion || !wsdashboard.ValidReplyID(rec.ReplyID) {
			return
		}
		if rec.ClosedAt != "" || rec.handedOff() {
			continue
		}
		if hasLegacyChildMailKeys(rec.unknown) {
			state, ok := legacyOutstandingMail(*rec, nil)
			if !ok {
				return
			}
			for _, item := range state.items {
				delete(stale, r.childAdmissionKey(*rec, "legacy", item.identity))
			}
		}
		if rec.DurableTurn != nil && rec.DurableTurn.ID == "" {
			return
		}
		if rec.Parent == nil {
			continue
		}
		if !wsdashboard.ValidReplyID(rec.Parent.ReplyID) || (rec.Parent.Kind != ParentLead && rec.Parent.Kind != ParentConversation) {
			return
		}
		if wl := rec.WSToolLoss; wl != nil && wl.Mail != nil {
			delete(stale, wl.Mail.Key)
		}
		if rec.TurnOpen || rec.DurableTurn != nil {
			delete(stale, r.childTurnKey(*rec))
		}
		if !rec.TurnOpen {
			// A provisional executor checkpoint has a terminal stamp but
			// the matching mail may already have been claimed by the lead.
			if rec.BoardSidecarRequest != "" && rec.isBoardSidecar() {
				delete(stale, r.childSettlementKey(*rec, rec.BoardSidecarMark))
			}
			r.protectChildTerminals(*rec, stale)
		}
	}
	r.finalizeChildMails(slices.Collect(maps.Keys(stale)))
}

// A runner without a registered durable backend skips the private table.
// Never infer absence from the common history projections alone.
func (r *Runner) noPrivateChildRecords() bool {
	if r.meta == nil {
		_, err := wsstate.Stat(filepath.Join(r.opts.Dir, wsmeta.DBName))
		return errors.Is(err, os.ErrNotExist)
	}
	rows, err := r.meta.DurableAgentRecords(context.Background())
	return err == nil && len(rows) == 0
}

// A launch failure may precede opening the turn. A rejected send can also
// cover only a prefix of the drain. Abandonment uses the original turn mark
// even when an interim checkpoint already voided that send.
func (r *Runner) protectChildTerminals(rec Record, stale map[string]struct{}) {
	// Mail alone can wake a worker without advancing Sends. A prior success
	// at that same mark cannot be the checkpoint for a failed launch.
	pending := len(rec.Mail) > 0 || len(rec.Reports) > 0 || len(rec.Queued) > 0
	protect := func(mark uint64) {
		last := rec.LastTurn
		if last == nil || mark > last.Mark || (pending && mark == last.Mark && last.Result.Status == TurnDone) {
			delete(stale, r.childSettlementKey(rec, mark))
		}
	}
	protect(rec.Sends)
	protect(rec.TurnMark)
	protect(rec.Drained)
	for _, input := range rec.Queued {
		protect(input.After)
	}
}
