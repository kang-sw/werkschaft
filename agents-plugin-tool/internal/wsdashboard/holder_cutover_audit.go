package wsdashboard

import (
	"context"
	"io"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

// cutoverAuditAction labels every audit record of the startup ladder.
const cutoverAuditAction = "cutover"

// withCutoverLadderAudit routes the structured audit records of process
// census/force-stop (wsproctree) and targeted holder stops (holderhub)
// to logw, one "dashboard: cutover audit {json}" line per record. A nil
// logw leaves ctx unchanged. The records carry no argv and no tokens.
func withCutoverLadderAudit(ctx context.Context, action string, logw io.Writer) context.Context {
	if logw == nil {
		return ctx
	}
	audit := wsproctree.CutoverAuditLineWriter(logw, "dashboard: cutover audit ")
	return holderhub.WithCutoverAudit(wsproctree.WithCutoverAudit(ctx, action, audit), action, audit)
}

// isolatedCutoverCensus and isolatedCutoverForceStop are the production
// ladder seams: a startup cutover only ever covers its own cache root.
func isolatedCutoverCensus(ctx context.Context, dir string) ([]wsproctree.Survivor, error) {
	return wsproctree.CensusWithOptions(ctx, dir, wsproctree.CutoverOptions{Scope: wsproctree.ScopeCacheIsolated, Action: cutoverAuditAction})
}

func isolatedCutoverForceStop(ctx context.Context, dir string) ([]wsproctree.Survivor, error) {
	return wsproctree.ForceStopWithOptions(ctx, dir, wsproctree.CutoverOptions{Scope: wsproctree.ScopeCacheIsolated, Action: cutoverAuditAction})
}
