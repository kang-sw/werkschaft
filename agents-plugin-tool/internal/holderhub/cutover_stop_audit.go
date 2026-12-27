package holderhub

import (
	"context"
	"time"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

type cutoverAuditContextValue struct {
	action string
	fn     func(wsproctree.CutoverAuditEvent)
}

type cutoverAuditContextKey struct{}

// WithCutoverAudit attaches a structured cutover audit callback to ctx
// for targeted Go holder stops during --cutover-stop-holders / cutover
// drain without altering existing exported holderhub signatures.
func WithCutoverAudit(ctx context.Context, action string, fn func(wsproctree.CutoverAuditEvent)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil && action == "" {
		return ctx
	}
	return context.WithValue(ctx, cutoverAuditContextKey{}, cutoverAuditContextValue{
		action: action,
		fn:     fn,
	})
}

func emitTargetedHolderAudit(ctx context.Context, kind string, record core.Record, signal, outcome string) {
	if ctx == nil {
		return
	}
	cv, ok := ctx.Value(cutoverAuditContextKey{}).(cutoverAuditContextValue)
	if !ok || cv.fn == nil {
		return
	}
	action := cv.action
	if action == "" {
		action = "cutover-targeted-stop"
	}
	if signal == "" {
		signal = "none"
	}
	birth := record.StartedAt
	if record.StartTicks != 0 {
		birth = birth + "#" + formatUint64(record.StartTicks)
	}
	cv.fn(wsproctree.CutoverAuditEvent{
		Timestamp:     time.Now().UTC().Format(time.RFC3339Nano),
		PID:           record.PID,
		PPID:          0,
		Image:         "ws-mcp",
		ImagePath:     "",
		Birth:         birth,
		MatchReason:   "targeted-holder",
		CacheEvidence: "holder-record:" + kind,
		Signal:        signal,
		Outcome:       outcome,
		Action:        action,
		Scope:         wsproctree.ScopeCacheIsolated.String(),
	})
}

func formatUint64(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
