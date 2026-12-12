package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// HarnessInstructionParts is the effective text of the two additive
// instruction levels for one destination: the harness level, then the
// harness-plus-exact-model level. Either may be "" (none, disabled, or an
// unknown model). Options.HarnessInstructions resolves it from global settings.
type HarnessInstructionParts struct {
	Harness string
	Model   string
}

// Text is the composed instruction part: the non-empty levels in order,
// separated by a blank line; "" when both are empty.
func (p HarnessInstructionParts) Text() string {
	var parts []string
	if text := strings.TrimSpace(p.Harness); text != "" {
		parts = append(parts, text)
	}
	if text := strings.TrimSpace(p.Model); text != "" {
		parts = append(parts, text)
	}
	return strings.Join(parts, "\n\n")
}

// harnessInstructionFingerprint identifies one level's applied text without
// storing it: "" for no text, otherwise the first 16 hex digits of the
// SHA-256 of the trimmed text (the bytes composition writes).
func harnessInstructionFingerprint(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// HarnessInstructionsApplied is the optional top-level Record member
// (harness_instructions_applied) stamped at each actual instruction setup
// this version performs: a fresh launch or thread start on every backend, and
// a resume only when the backend's LifecyclePolicy.ResumeReappliesInstructions
// says the adapter re-applies the composed text. Holder reattach and native
// compaction never stamp.
//
// The stamp is trusted only while Harness equals the record's Backend and the
// process identity matches: HolderID equal to the record's current HolderID,
// or, for a holderless process (HolderID ""), DaemonInstance equal to the
// running daemon's per-start nonce (Runner.instance). Anything else (an older
// daemon's relaunch under a new holder, a rewrite that dropped the member, a
// holderless stamp read by a later daemon start) reads as unknown.
type HarnessInstructionsApplied struct {
	// Harness is the backend registration name the setup composed for.
	Harness string `json:"harness"`
	// Model is the exact resolved model ID at setup ("" unknown).
	Model string `json:"model,omitempty"`
	// HarnessFingerprint and ModelFingerprint identify the applied text of
	// each level (harnessInstructionFingerprint); "" means none applied.
	HarnessFingerprint string `json:"harness_fp,omitempty"`
	ModelFingerprint   string `json:"model_fp,omitempty"`
	// HolderID is the session holder of the process that received the setup;
	// "" for a holderless process.
	HolderID string `json:"holder_id,omitempty"`
	// DaemonInstance is the per-start nonce of the daemon that stamped it.
	DaemonInstance string `json:"daemon_instance,omitempty"`
}

// Harness instruction status values (HarnessInstructionsStatus.State).
const (
	// HarnessInstructionsCurrent: the trusted stamp matches the current
	// effective text of both levels for the record's harness and model.
	HarnessInstructionsCurrent = "current"
	// HarnessInstructionsPending: the trusted stamp differs from the current
	// effective text of at least one level (a live model switch, or a
	// Settings edit, disable or reset); it clears only at the next setup.
	HarnessInstructionsPending = "pending"
	// HarnessInstructionsUnknown: no trusted stamp exists, so nothing is
	// claimed as applied or removed, whatever the effective text is.
	HarnessInstructionsUnknown = "unknown"
)

// Stale level names (HarnessInstructionsStatus.Stale).
const (
	HarnessInstructionsLevelHarness = "harness"
	HarnessInstructionsLevelModel   = "model"
)

// HarnessInstructionsStatus is a running session's instruction state, derived
// on read from its trusted stamp and the current effective settings. Nil on
// a State when the session runs no process or composes no harness
// instructions (companion body and Rig Studio sessions, web-research-only
// helpers).
type HarnessInstructionsStatus struct {
	State string `json:"state"`
	// Stale names the levels whose applied text differs, harness first; set
	// only when State is pending.
	Stale []string `json:"stale,omitempty"`
	// AppliedModel is the model ID recorded at the last trusted setup.
	AppliedModel string `json:"applied_model,omitempty"`
}
