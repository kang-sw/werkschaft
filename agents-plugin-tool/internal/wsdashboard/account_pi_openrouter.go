package wsdashboard

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

type piOpenRouterRecheckResponse struct {
	SlotID     string                      `json:"slot_id"`
	OpenRouter *wscred.PiOpenRouterSummary `json:"openrouter"`
}

// handleAccountPiOpenRouterRecheck forces one coalesced probe for an
// existing Pi slot's OpenRouter credential (api_key or OAuth). A present but
// ineligible OAuth credential (empty access, elapsed/malformed expiry)
// returns an unverified summary with no probe. The caller
// (handleAccountPi) already enforced localViewer, same-origin, no-store and
// method guards.
func (d *Daemon) handleAccountPiOpenRouterRecheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SlotID string `json:"slot_id"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	slotID := strings.TrimSpace(body.SlotID)
	if slotID == "" || !wscred.ValidAccountSlotID(slotID) {
		accountError(w, http.StatusBadRequest, "invalid_slot_id")
		return
	}
	// Resolve without creating directories: unknown slots and missing homes are
	// reported as absent rather than materialized by a read/recheck.
	dir, ok := d.piSlotDir(slotID)
	if !ok || strings.TrimSpace(dir) == "" {
		accountError(w, http.StatusNotFound, "account_slot_not_found")
		return
	}
	summary, err := d.recheckPiOpenRouter(r.Context(), slotID, dir)
	if errors.Is(err, wscred.ErrPiOpenRouterIneligible) {
		// Present but no longer probeable: keep identity, drop no warm
		// workers, and report unverified without a network call.
		d.refreshAccountView()
		writeJSON(w, http.StatusOK, piOpenRouterRecheckResponse{SlotID: slotID, OpenRouter: &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}})
		return
	}
	if err != nil {
		// A failed fresh read may mean the credential is now absent;
		// drop any memoized prior-key snapshot so later reads cannot show it.
		if !errors.Is(err, wscred.ErrOpenRouterFingerprintMismatch) &&
			!errors.Is(err, context.Canceled) &&
			!errors.Is(err, context.DeadlineExceeded) {
			piSlotProviders.invalidate(dir)
		}
		d.refreshAccountView()
		piOpenRouterRecheckError(w, err)
		return
	}
	if summary == nil {
		summary = &wscred.PiOpenRouterSummary{Verification: openRouterVerificationUnverified}
	}
	// Recheck verifies existing credentials without mutating them, so refresh
	// account views without invalidating warm workers.
	d.refreshAccountView()
	writeJSON(w, http.StatusOK, piOpenRouterRecheckResponse{SlotID: slotID, OpenRouter: summary})
}

// piOpenRouterRecheckError maps probe/store failures to fixed account codes so
// neither raw key material nor upstream errors reach the browser.
func piOpenRouterRecheckError(w http.ResponseWriter, err error) {
	if errors.Is(err, wscred.ErrOpenRouterFingerprintMismatch) ||
		errors.Is(err, wscred.ErrOpenRouterKeyChanged) {
		accountError(w, http.StatusConflict, "credential_changed")
		return
	}
	accountStoreError(w, err)
}
