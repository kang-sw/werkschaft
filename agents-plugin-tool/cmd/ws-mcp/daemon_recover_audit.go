package main

import (
	"io"

	"github.com/kang-sw/devenv/internal/wsproctree"
)

// daemonRecoverScope maps an acting daemon-recover action to its
// process scope. Only uninstall and locked-install widen to every
// same-user cache root: they must free binaries that a sibling cache
// may still hold open. Everything else stays on the target cache root.
func daemonRecoverScope(action string) wsproctree.CutoverScope {
	switch action {
	case daemonRecoverActionUninstall, daemonRecoverActionLockedInstall:
		return wsproctree.ScopeGlobalSameUser
	default:
		return wsproctree.ScopeCacheIsolated
	}
}

// cutoverOptions builds the explicit scope and audit sink of one acting
// run. Whether dir holds established daemon state is decided here, once,
// before anything is stopped: a daemon removes its endpoint file as it
// exits, and that must not end the durable trail halfway.
func (d daemonRecoverDeps) cutoverOptions(action, dir string) wsproctree.CutoverOptions {
	return wsproctree.CutoverOptions{
		Scope:  daemonRecoverScope(action),
		Action: action,
		Audit:  daemonRecoverAuditSink(d.auditWriter, dir, d.hasEstablishedState(dir)),
	}
}

// daemonRecoverAuditSink writes each audit record as one JSON line to
// the bounded owner-only <dir>/cutover-audit.log and to w (stderr in
// production, never stdout). The file exists because Desktop and the
// installer discard this helper's stderr. It is written only when
// established is true: on an absent or pristine cache it would make an
// older binary treat a first start as a cutover. Every write is best
// effort, so logging never blocks a recovery; the file comes first
// because a closed stderr pipe can end the process.
func daemonRecoverAuditSink(w io.Writer, dir string, established bool) func(wsproctree.CutoverAuditEvent) {
	return func(ev wsproctree.CutoverAuditEvent) {
		line := wsproctree.FormatCutoverAuditEvent(ev)
		if established {
			_ = wsproctree.AppendBoundedCutoverAuditLog(dir, wsproctree.CutoverAuditMaxBytes, line)
		}
		_, _ = io.WriteString(w, line+"\n")
	}
}
