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
	Generation string       `json:"generation"`
	Revision   uint64       `json:"revision"`
	Cards      []RouterCard `json:"cards"`
}

// RouterCard keeps its send position from dispatch through completion.
type RouterCard struct {
	ID        string   `json:"id"`
	Route     string   `json:"route"`
	Agent     string   `json:"agent"`
	Query     string   `json:"query"`
	SentAt    int64    `json:"sent_at"`
	Status    string   `json:"status"` // running, done, failed or interrupted
	Answer    string   `json:"answer,omitempty"`
	Citations []string `json:"citations,omitempty"`
	Dismissed bool     `json:"dismissed,omitempty"`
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

type PageRouterHost interface {
	ClassifyPageInput(ctx context.Context, replyID string, entry wsinbox.Entry) PageRoute
}

// RouterChanged invalidates the page after a router revision, including
// dismiss/restore. This never sends an inbox signal to the Lead.
func (d *Daemon) RouterChanged(replyID string) {
	if d.broker != nil && replyID != "" {
		d.broker.wake(replyID)
	}
}
