// The user router is optional. A daemon without the host or a rejected
// admission keeps the ordinary hosted inbox path.
package wsdashboard

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

// RouterSnapshot belongs to one open Lead and one daemon lifetime. Revision
// orders updates within that opaque generation, including dismiss/restore.
type RouterSnapshot struct {
	Generation     string                `json:"generation"`
	Revision       uint64                `json:"revision"`
	Cards          []RouterCard          `json:"cards"`
	RuntimeFailure *RouterRuntimeFailure `json:"runtime_failure,omitempty"`
}

// RouterRuntimeFailure identifies the latest failure before a card existed
// in this generation. Reason and SubReason are fixed codes, never raw output.
type RouterRuntimeFailure struct {
	ID        string `json:"id"`
	Reason    string `json:"reason"`
	SubReason string `json:"sub_reason,omitempty"`
}

type routerDiagnosticsHost interface {
	RecordRouterHTTPSkip(replyID, reason string)
}

// RouterCard keeps its send position from dispatch through completion.
type RouterCard struct {
	ID          string `json:"id"`
	Route       string `json:"route"`
	RouteReason string `json:"route_reason,omitempty"`
	Agent       string `json:"agent"`
	Query       string `json:"query"`
	SentAt      int64  `json:"sent_at"`
	Status      string `json:"status"` // running, done, failed or interrupted
	Answer      string `json:"answer,omitempty"`
	AnswerHTML  string `json:"answer_html,omitempty"`
	// Attachments stay in the owning Lead's history for handoff.
	Attachments []wsinbox.RouterAttachment `json:"-"`
	Citations   []string                   `json:"citations,omitempty"`
	Dismissed   bool                       `json:"dismissed,omitempty"`
	// EscalationState mirrors the live Lead escalation (sending, sent or
	// failed). It is absent when none was claimed; stale daemons omit it.
	EscalationState string `json:"escalation_state,omitempty"`
}

// RouterHistoryHost returns immutable snapshots. Updates name their
// generation so stale pages cannot mutate a replacement session.
type RouterHistoryHost interface {
	RouterHistory(replyID string) RouterSnapshot
	SetRouterDismissed(replyID, generation, id string, dismissed bool) bool
}

// PageRoute is a tentative classification. Admit runs under PageInput on
// the corresponding normalized entry. On false, ownership stays with the
// caller. A successful admission starts work after page locks are released.
type PageRoute interface {
	Admit(record wsinbox.Record) bool
	Start()
}

// LeadPageRoute leaves ownership with the inbox. SteerAtCommit combines
// the classifier verdict with the live Lead state and caller capability.
// It runs inside PageInput before publishing the staged user entry.
type LeadPageRoute interface {
	PageRoute
	SteerAtCommit(canSteer bool) bool
}

// BoardPageRoute optionally takes ownership of board input under the same
// locks as Admit. Success requires durable forwarding of the original
// record, including its answer journal, before returning true.
type BoardPageRoute interface {
	AdmitBoard(record wsinbox.Record) bool
}

type PageRouterHost interface {
	ClassifyPageInput(ctx context.Context, replyID string, entry wsinbox.Entry) PageRoute
}

type routerRevisionHost interface {
	RouterRevision(replyID string) (generation string, revision uint64)
}

func (d *Daemon) routerRevision(replyID string, view *SessionView) (string, uint64) {
	host, ok := d.agents.(RouterHistoryHost)
	if !ok || view == nil || !view.Hosted || view.IsChild {
		return "", 0
	}
	if fast, ok := host.(routerRevisionHost); ok {
		return fast.RouterRevision(replyID)
	}
	snapshot := host.RouterHistory(replyID)
	return snapshot.Generation, snapshot.Revision
}

// RouterChanged signals only this Lead's local subscribers. History lives
// outside the page render, so leave the shared render and its stores current.
func (d *Daemon) RouterChanged(replyID string) {
	b := d.broker
	if b == nil || replyID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subs {
		if sub.router == replyID {
			b.signal(sub)
		}
	}
}
