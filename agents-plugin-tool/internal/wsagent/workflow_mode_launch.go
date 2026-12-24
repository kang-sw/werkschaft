package wsagent

import (
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflow_mode_launch.go carries the one captured pre-MCP workflow-mode
// launch target for a hosted lead: capture it once before MCP attachment,
// thread that same value to the manual/native-auto renders and the MCP
// token, and publish the durable stamp only after the launch succeeds.
// The forced-rotation apply path stages its start's stamp and publishes
// it only once the whole rotation (checkpoint included) succeeds.

// workflowModeDefault is the logical mode every unstamped or
// untrusted-stamp record reads as: the builtin default.
func workflowModeDefault() wsflowmode.ModeID {
	return wsflowmode.DefaultID()
}

// appliedWorkflowMode is the pure, validated read of a record's stamped
// launch mode. It returns the stamped mode only when the stamp names a
// registered mode AND its binding still matches the record's launch
// identity with positive evidence. Every other shape — empty stamp,
// unknown mode, missing/mismatched binding, or a binding with neither a
// matching holder nor a matching native session/file — reads as the
// logical wsflow baseline and synthesizes nothing. It never mutates rec
// and is safe on a copy taken at any lifecycle point, including after
// retireHolder cleared HolderID or a session-id event has not landed yet.
func appliedWorkflowMode(rec Record) wsflowmode.ModeID {
	mode, _ := validatedAppliedWorkflowMode(rec)
	return mode
}

// validatedAppliedWorkflowMode is appliedWorkflowMode plus its verdict:
// the stamped mode and true only for a registered stamp whose binding
// (a) agrees with the record on reply id and backend, (b) carries no
// contradictory identity — a holder, session id, or session file present
// on both sides and differing rejects the stamp even when another field
// matches — and (c) carries positive evidence: a non-empty matching
// holder, native session id, or session file. Condition (c) is what a
// retired-holder or durable (holderless) resume validates against: the
// matching native session/file. A binding whose holder matches but whose
// session was cleared still validates through the holder; a binding with
// no matching holder and no matching session/file never validates, so a
// bare reply/backend match cannot resurrect a stamp.
func validatedAppliedWorkflowMode(rec Record) (wsflowmode.ModeID, bool) {
	mode := wsflowmode.ModeID(strings.TrimSpace(rec.WorkflowModeApplied))
	spec, ok := wsflowmode.Get(mode)
	if !ok || spec.ID != mode {
		return workflowModeDefault(), false
	}
	b := rec.WorkflowModeBinding
	if b == nil || b.ReplyID == "" || b.ReplyID != rec.ReplyID || b.Backend == "" || b.Backend != rec.Backend {
		return workflowModeDefault(), false
	}
	if workflowIdentityContradicts(b.HolderID, rec.HolderID) ||
		workflowIdentityContradicts(b.SessionID, rec.SessionID) ||
		workflowIdentityContradicts(b.SessionFile, rec.SessionFile) {
		return workflowModeDefault(), false
	}
	holderMatch := b.HolderID != "" && b.HolderID == rec.HolderID
	sessionMatch := b.SessionID != "" && b.SessionID == rec.SessionID
	fileMatch := b.SessionFile != "" && b.SessionFile == rec.SessionFile
	if !holderMatch && !sessionMatch && !fileMatch {
		return workflowModeDefault(), false
	}
	return mode, true
}

func workflowIdentityContradicts(bindingValue, recordValue string) bool {
	return bindingValue != "" && recordValue != "" && bindingValue != recordValue
}

// AppliedWorkflowMode is appliedWorkflowMode for the daemon command and
// the MCP render layer, which bind renders to a stamped record instead
// of threading a launch capture. The validation rules are identical.
func AppliedWorkflowMode(rec Record) wsflowmode.ModeID {
	return appliedWorkflowMode(rec)
}

// workflowModeBindingFor builds the launch identity a successful launch
// stamps beside its mode. Session identity comes from the caller, never
// from rec: a rotation's fresh record has its SessionID cleared for the
// start while the live conv record still names the old session until the
// checkpoint lands, so the start's launch input (the StartSpec the
// backend resumed/started from) is the only trustworthy source.
func workflowModeBindingFor(rec Record, holderID, launchSessionID, launchSessionFile string) *workflowModeBinding {
	return &workflowModeBinding{
		ReplyID:     rec.ReplyID,
		Backend:     rec.Backend,
		HolderID:    holderID,
		SessionID:   launchSessionID,
		SessionFile: launchSessionFile,
	}
}

// stampWorkflowMode publishes a successful launch's mode and binding in
// one write. It validates mode against the registry and refuses an
// unknown one, leaving any prior stamp intact; callers run it only
// after the backend start (or rotation) succeeded, inside the same
// record update that installs the new holder.
func stampWorkflowMode(rec *Record, mode wsflowmode.ModeID, holderID, launchSessionID, launchSessionFile string) {
	if _, ok := wsflowmode.Get(mode); !ok {
		return
	}
	rec.WorkflowModeApplied = string(mode)
	rec.WorkflowModeBinding = workflowModeBindingFor(*rec, holderID, launchSessionID, launchSessionFile)
}

// stagedWorkflowModeStamp is a successful start's stamp held back from
// the record until the operation that owns the start completes. An
// external rotation starts the replacement process before its audit
// checkpoint commits, so publishing at start would stamp the new mode
// even when the checkpoint then fails; staging keeps the previous
// applied stamp authoritative until the rotation publishes it.
type stagedWorkflowModeStamp struct {
	mode        wsflowmode.ModeID
	holderID    string
	sessionID   string
	sessionFile string
}

// beginWorkflowModeStart arms the explicit rotation target for one
// start attempt. captureWorkflowMode consumes the target, so callers
// set it before every start the target must govern and call
// endWorkflowModeStart afterwards to drop any unconsumed remainder.
// An empty target arms deferral only: the start still captures fresh
// (or validated-resume) per captureWorkflowMode, but its stamp stages
// instead of publishing, for rotations whose audit/transfer settlement
// owns publication.
func (c *conv) beginWorkflowModeStart(target wsflowmode.ModeID, deferStamp bool) {
	c.workflowModeTarget = target
	c.workflowModeStampDeferred = deferStamp
}

// endWorkflowModeStart clears the explicit target and deferral a
// start attempt did not consume, so neither can leak into an unrelated
// later launch. A staged stamp survives: it belongs to the rotation,
// which publishes or rolls it back at completion.
func (c *conv) endWorkflowModeStart() {
	c.workflowModeTarget = ""
	c.workflowModeStampDeferred = false
}

// applyStagedWorkflowModeStamp folds a staged stamp into rec, bound to
// the launch identity the start captured. It reports whether a stamp
// was staged.
func (c *conv) applyStagedWorkflowModeStamp(rec *Record) bool {
	s := c.workflowModeStagedStamp
	if s == nil {
		return false
	}
	stampWorkflowMode(rec, s.mode, s.holderID, s.sessionID, s.sessionFile)
	return true
}

// rollbackWorkflowModeStamp drops a staged stamp without publishing
// it, leaving the record's previous applied stamp intact.
func (c *conv) rollbackWorkflowModeStamp() {
	c.workflowModeStagedStamp = nil
}

// noteWorkflowSessionID folds a backend session-id event into the
// binding, in place of the (possibly empty) launch-input identity the
// stamp captured. A backend that only reports its session after start
// (or assigns a new one on resume) must not invalidate its own stamp.
// The binding pointer is replaced, never mutated, so record copies
// already handed out keep the snapshot they read.
//
// The OLD binding must validate against the record's pre-event identity
// before anything is folded in: callers invoke this before overwriting
// rec.SessionID with the event id, so a reassignment validates against
// the session the launch actually resumed/started with. An untrusted
// binding — contradictory holder/session/file, or no positive holder or
// session/file match — is left untouched and reads untrusted; folding
// the event id in would let a backend report launder a stamp that never
// validated into a trusted one.
func (rec *Record) noteWorkflowSessionID(sessionID string) {
	b := rec.WorkflowModeBinding
	if b == nil || sessionID == "" || b.SessionID == sessionID {
		return
	}
	if _, ok := validatedAppliedWorkflowMode(*rec); !ok {
		return
	}
	next := *b
	next.SessionID = sessionID
	rec.WorkflowModeBinding = &next
}

// resolveWorkflowMode resolves the effective workflow mode fresh for a
// record about to launch: session > project > repo > global > builtin
// through the layered resolver (the same walk callerWorkflowMode uses
// for discovery), then the registry plain-folder fallback. It is the
// fresh-launch capture ONLY — resumes and reattachments reuse
// appliedWorkflowMode so a mid-session config edit never flips a live
// session's tools under its installed manual.
func (r *Runner) workflowModeConfigOptions(rec Record) wsconfig.Options {
	if r == nil {
		return wsconfig.Options{}
	}
	cfg := r.opts.Config
	cfg.RepoRoot = rec.Root
	if roots, ok := r.opts.Keys.(interface{ Root(string) (string, bool) }); ok {
		if root, found := roots.Root(rec.WSKey); found {
			cfg.RepoRoot = root
		}
	}
	return cfg
}

func (r *Runner) resolveWorkflowMode(rec Record) wsflowmode.ResolvedMode {
	if r == nil {
		return wsflowmode.Resolve("", string(wsconfig.ScopeBuiltin), false)
	}
	return r.scopedWorkflowMode(r.workflowModeConfigOptions(rec), rec.WSKey)
}

// captureWorkflowMode settles the one launch target for a lead process
// start. It runs on the conv loop before retireHolder or any other
// record mutation, so a genuine resume validates against the holder
// and session identity the previous process stamped, never the
// half-retired record. Rules:
//
//   - An explicit actor-set c.workflowModeTarget (the accepted
//     forced-rotation apply, set by the apply path before start) wins
//     on a non-attach start only; it is consumed here so a stale target
//     can never govern a later unrelated launch. Set it again before
//     every restart attempt it should govern.
//   - A genuine resume (a recorded backend session the launch resumes,
//     except a durable session id minted by this very attempt's
//     preassign, which c.workflowModeDurableFresh marks, or its persisted
//     WorkflowModeDurableFreshSessionID marker surviving a failed first
//     start across a restart) reuses the validated applied mode — wsflow
//     for a legacy unstamped record — even when the backend reapplies
//     instructions on resume: other instructions may refresh, the
//     workflow prompt does not.
//   - A fresh launch resolves the scoped config now.
//   - Attach/reattach always reuses the validated applied mode and
//     never captures fresh; a target set for a restart does not leak
//     into a rejoin.
//
// The capture also settles c.workflowModeStampEligible, consumed by the
// successful-start stamp in runner_lead_start: fresh launches, explicit
// targets, and resumes whose stamp VALIDATED may publish a (possibly
// re-bound) stamp after success. A legacy or untrusted resume captures
// the wsflow baseline for this launch but must not synthesize a
// persisted stamp — leaving the record unstamped (or its untrusted stamp
// untouched) until a fresh launch or an explicit rotation earns one.
// Sessions whose instructions carry no workflow manual (companion body
// and Rig Studio roles, web-research-only helpers) capture "" and keep
// the legacy default on every surface, matching
// harnessInstructionsEligible.
func (c *conv) captureWorkflowMode(rec Record, attach bool) wsflowmode.ModeID {
	target := c.workflowModeTarget
	durableFresh := c.workflowModeDurableFresh
	c.workflowModeTarget = ""
	c.workflowModeDurableFresh = false
	c.workflowModeStampEligible = false
	if !harnessInstructionsEligible(rec) {
		return ""
	}
	if attach {
		return appliedWorkflowMode(rec)
	}
	if _, ok := wsflowmode.Get(target); ok {
		c.workflowModeStampEligible = true
		return target
	}
	// A durable id minted by a first attempt that never succeeded —
	// marked in-process by workflowModeDurableFresh or persisted on the
	// record so the marker survives a daemon restart between the failed
	// attempt and its retry — is a first launch, not a genuine resume.
	durableFresh = durableFresh || workflowModeDurableFreshSession(rec)
	resumed := (rec.SessionID != "" || rec.SessionFile != "") && !durableFresh
	if resumed {
		mode, validated := validatedAppliedWorkflowMode(rec)
		c.workflowModeStampEligible = validated
		return mode
	}
	c.workflowModeStampEligible = true
	return c.r.resolveWorkflowMode(rec).EffectiveID
}

// workflowModeDurableFreshSession reports whether rec carries the
// persisted marker tying its recorded session id to a durable first
// launch attempt that has not yet succeeded. The marker names the exact
// minted id, so a later genuine resume of a different (or subsequently
// assigned) session never reads as fresh.
func workflowModeDurableFreshSession(rec Record) bool {
	return rec.WorkflowModeDurableFreshSessionID != "" &&
		rec.WorkflowModeDurableFreshSessionID == rec.SessionID
}
