package wsagent

import (
	"context"
	"errors"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
)

// AuditWindowReader reads bounded current-window evidence independently of
// the full RAW view used by inspection clients.
type AuditWindowReader interface {
	CurrentWindow(context.Context, string, wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error)
	LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error)
}

var _ AuditWindowReader = (*wsauditstore.Store)(nil)

// ErrAuditUnavailable marks explicitly disabled or unavailable audit capture.
var ErrAuditUnavailable = errors.New("audit evidence unavailable")

type unavailableAuditWindow struct{}

func (unavailableAuditWindow) CurrentWindow(context.Context, string, wsauditstore.WindowReadLimits) (wsauditstore.CompactionWindow, error) {
	return wsauditstore.CompactionWindow{}, ErrAuditUnavailable
}
func (unavailableAuditWindow) LatestCompaction(context.Context, string) (wsaudit.Envelope, bool, error) {
	return wsaudit.Envelope{}, false, ErrAuditUnavailable
}

func (r *Runner) auditWindow() AuditWindowReader {
	if r == nil {
		return unavailableAuditWindow{}
	}
	r.mu.Lock()
	reader, sink := r.opts.AuditWindow, r.opts.AuditSink
	r.mu.Unlock()
	if reader != nil {
		return reader
	}
	if reader, ok := sink.(AuditWindowReader); ok {
		return reader
	}
	return unavailableAuditWindow{}
}
