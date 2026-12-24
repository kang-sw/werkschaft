package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// holderCutoverStopTimeout bounds the whole opt-in stop. It clamps even a
// caller-supplied longer deadline so a refused opt-in attempt finishes well
// inside the desktop successor wait (90s); an earlier parent deadline still
// wins through context composition.
const holderCutoverStopTimeout = 45 * time.Second

// cutoverOwnerEnv carries the consented legacy-rescue dead-owner proof from
// the desktop starter into the staged daemon's launch environment. It is
// read and consumed only here, in the production opt-in stop that runs under
// dashboard.lock on the first 0.56 crossing; the --cutover-stop-holders flag
// alone never suffices. The value is JSON of holderhub.DeadOwnerProof
// ({"pid":123,"version":"0.55.12","content_hash":"<64 lowercase hex>"})
// captured from the authenticated prior-minor daemon's /health before it
// was drained. No credential is ever logged from it.
const cutoverOwnerEnv = "WS_DASHBOARD_CUTOVER_OWNER"

// consumeCutoverOwnerProof reads and immediately unsets cutoverOwnerEnv so
// the proof is neither left in the active daemon's environment nor
// propagated to holder generations spawned later. Absence is the ordinary
// path (present=false). A present value must decode as exactly one strict
// JSON DeadOwnerProof object (unknown fields, trailing data, and wrong
// types refused) and pass holderhub's format validation; anything else is
// an error and the caller fails closed before touching holder state.
// The standalone form keeps the historical strict 0.55.x validation;
// the production locked start uses consumeCutoverOwnerProofForCandidate
// with the candidate-relative validation instead.
func consumeCutoverOwnerProof() (proof holderhub.DeadOwnerProof, present bool, err error) {
	return consumeCutoverOwnerProofWith(holderhub.ValidateDeadOwnerProof)
}

// consumeCutoverOwnerProofForCandidate is consumeCutoverOwnerProof with
// candidate-relative dead-owner validation: the proof version must name
// the minor immediately below candidateVersion. JSON strictness is
// identical. An empty candidateVersion falls back to the standalone
// historical validation.
func consumeCutoverOwnerProofForCandidate(candidateVersion string) (holderhub.DeadOwnerProof, bool, error) {
	if candidateVersion == "" {
		return consumeCutoverOwnerProof()
	}
	return consumeCutoverOwnerProofWith(func(proof holderhub.DeadOwnerProof) error {
		return holderhub.ValidateDeadOwnerProofForCandidate(proof, candidateVersion)
	})
}

func consumeCutoverOwnerProofWith(validate func(holderhub.DeadOwnerProof) error) (proof holderhub.DeadOwnerProof, present bool, err error) {
	raw, ok := os.LookupEnv(cutoverOwnerEnv)
	if !ok {
		return holderhub.DeadOwnerProof{}, false, nil
	}
	if err := os.Unsetenv(cutoverOwnerEnv); err != nil {
		return holderhub.DeadOwnerProof{}, true, fmt.Errorf("consume cutover owner proof: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&proof); err != nil {
		return holderhub.DeadOwnerProof{}, true, fmt.Errorf("decode cutover owner proof: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return holderhub.DeadOwnerProof{}, true, fmt.Errorf("decode cutover owner proof: trailing data")
		}
		return holderhub.DeadOwnerProof{}, true, fmt.Errorf("decode cutover owner proof: %w", err)
	}
	if err := validate(proof); err != nil {
		return holderhub.DeadOwnerProof{}, true, fmt.Errorf("invalid cutover owner proof: %w", err)
	}
	return proof, true, nil
}

// cutoverCandidateVersionKey carries the locked-start candidate version
// into the production targeted stop without changing the hook signature
// tests inject. Only stopPriorMinorHolders reads it; absence preserves
// the standalone historical behavior exactly.
type cutoverCandidateVersionKey struct{}

func withCutoverCandidateVersion(ctx context.Context, candidateVersion string) context.Context {
	if candidateVersion == "" {
		return ctx
	}
	return context.WithValue(ctx, cutoverCandidateVersionKey{}, candidateVersion)
}

func cutoverCandidateVersion(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(cutoverCandidateVersionKey{}).(string)
	return v
}

// stopPriorMinorHolders is the production opt-in (--cutover-stop-holders)
// stop routine run under dashboard.lock on a first crossing, before the
// fail-closed re-preflight and any minor-floor advancement. Its only
// production caller is the crossing+opt-in gate in daemon start, which is
// what scopes the env proof read below to an explicit stop on a first 0.56
// crossing. Legacy Python holder remains refuse as the non-modal unresolved
// class without any stop attempt; Go holders delegate to holderhub, which
// never issues Ack: retirement requires Ack already observed from the
// original consumer for every affected exit, except a holder whose owner
// is OS-proven dead under the env proof and whose complete inventory is
// exclusively exited with every unacked child detached from any other
// consumer. Every failure is classified ErrCutoverRecordsUnresolved so a
// refused opt-in attempt never re-opens the confirmation modal.
func stopPriorMinorHolders(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	if dir == "" {
		return fmt.Errorf("%w: holder cutover stop requires a dashboard directory", ErrCutoverRecordsUnresolved)
	}
	candidateVersion := cutoverCandidateVersion(ctx)
	var proof holderhub.DeadOwnerProof
	var hasProof bool
	var err error
	if candidateVersion != "" {
		proof, hasProof, err = consumeCutoverOwnerProofForCandidate(candidateVersion)
	} else {
		proof, hasProof, err = consumeCutoverOwnerProof()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	ctx, cancel := context.WithTimeout(ctx, holderCutoverStopTimeout)
	defer cancel()
	if err := wsholder.PreflightLegacyHolders(ctx, dir); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	if hasProof {
		if candidateVersion != "" {
			if err := holderhub.StopPriorMinorHoldersForDeadOwnerCandidate(ctx, dir, proof, candidateVersion); err != nil {
				return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
			}
		} else if err := holderhub.StopPriorMinorHoldersForDeadOwner(ctx, dir, proof); err != nil {
			return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
		}
	} else if err := holderhub.StopPriorMinorHolders(ctx, dir); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	// Read-only quiescence proof under the same dashboard.lock: refuse
	// while any live process/socket, empty holder, or pending-restart
	// record remains, so a stop that left residue cannot be mistaken
	// for a clean cutover hand-off.
	if err := holderhub.VerifyCutoverQuiescent(ctx, dir); err != nil {
		return fmt.Errorf("%w: %w", ErrCutoverRecordsUnresolved, err)
	}
	return nil
}
