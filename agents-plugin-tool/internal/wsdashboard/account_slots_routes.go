package wsdashboard

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
)

func (d *Daemon) handleAccountOpenAISwitch(w http.ResponseWriter, r *http.Request, store browserCredentialStore) {
	var body struct {
		ClientID string `json:"client_id"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	clientID := strings.TrimSpace(body.ClientID)
	if clientID == "" {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := store.SetActiveOpenAIAccount(clientID); err != nil {
		switch {
		case errors.Is(err, wscred.ErrOpenAIAccountNotFound):
			accountError(w, http.StatusNotFound, "account_not_found")
		case errors.Is(err, wscred.ErrOpenAITokensMissing):
			accountError(w, http.StatusUnprocessableEntity, "tokens_missing")
		case errors.Is(err, wscred.ErrOpenAIPlanDisabled):
			accountError(w, http.StatusUnprocessableEntity, "plan_disabled")
		case errors.Is(err, wscred.ErrConsentRequired):
			accountError(w, http.StatusUnprocessableEntity, "consent_required")
		default:
			accountStoreError(w, err)
		}
		return
	}
	d.accountChanged()
	writeJSON(w, http.StatusOK, struct {
		ClientID string `json:"client_id"`
		Mode     string `json:"mode"`
	}{ClientID: clientID, Mode: "immediate"})
}

func (d *Daemon) handleAccountSlotsAdd(w http.ResponseWriter, r *http.Request) {
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	var body struct {
		Harness   string `json:"harness"`
		SlotID    string `json:"slot_id"`
		Label     string `json:"label"`
		ConfigDir string `json:"config_dir"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	harness := strings.TrimSpace(body.Harness)
	if !wscred.SupportedSlotHarness(harness) {
		accountError(w, http.StatusBadRequest, "account_slot_unsupported")
		return
	}
	// AgY slots are managed homes created by sign-in. An arbitrary folder could
	// alias the default account's home (the default has no resolvable home to
	// compare against), so adding an existing folder is not supported.
	if isAgySlotHarness(harness) {
		accountError(w, http.StatusBadRequest, "unmanaged_slot_unsupported")
		return
	}
	slotID := deriveSlotID(harness, body.SlotID, body.Label)
	if !wscred.ValidAccountSlotID(slotID) || slotID == wscred.DefaultAccountSlotID {
		accountError(w, http.StatusBadRequest, "invalid_slot_id")
		return
	}
	configDir := strings.TrimSpace(body.ConfigDir)
	if configDir == "" || !filepath.IsAbs(configDir) {
		accountError(w, http.StatusBadRequest, "invalid_config_dir")
		return
	}
	cleanDir := filepath.Clean(configDir)
	info, err := os.Stat(cleanDir)
	if err != nil || !info.IsDir() {
		accountError(w, http.StatusUnprocessableEntity, "config_dir_not_found")
		return
	}
	// Reject aliasing the harness's default home as an isolated custom slot
	// (D14: default home stays the implicit default slot).
	var explicitHome string
	if d.planUsage != nil {
		explicitHome = d.planUsage.explicitHome
	}
	defaultHome := wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
		Harness:      harness,
		ExplicitHome: explicitHome,
	})
	if defaultHome != "" && sameSlotPath(cleanDir, defaultHome) {
		accountError(w, http.StatusUnprocessableEntity, "config_dir_is_default")
		return
	}
	slot, err := d.accountSlots.AddSlot(wscred.AccountSlot{
		ID:        slotID,
		Harness:   harness,
		Label:     strings.TrimSpace(body.Label),
		ConfigDir: cleanDir,
		Managed:   false,
	})
	if err != nil {
		accountSlotError(w, err)
		return
	}
	piSlotProviders.invalidateAll()
	d.notifyPiRuntimeChanged()
	d.accountChanged()
	writeJSON(w, http.StatusOK, slot)
}

func (d *Daemon) handleAccountSlotsRemove(w http.ResponseWriter, r *http.Request) {
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	var body struct {
		Harness   string `json:"harness"`
		SlotID    string `json:"slot_id"`
		DeleteDir bool   `json:"delete_dir"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	harness := strings.TrimSpace(body.Harness)
	slotID := strings.TrimSpace(body.SlotID)
	if !wscred.SupportedSlotHarness(harness) || slotID == "" {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	// Pair with start preparation so removal cannot pass its busy check
	// before a concurrent re-auth arms cancel.
	d.slotSignIn.mutationMu.Lock()
	defer d.slotSignIn.mutationMu.Unlock()
	if d.piLoginBusyForSlot(harness, slotID) || d.slotSignInBusyForSlot(harness, slotID) {
		accountError(w, http.StatusConflict, "login_in_progress")
		return
	}
	slot, exists := d.accountSlots.ResolveSlot(harness, slotID)
	removeSlot := d.accountSlots.RemoveSlotWithRevision
	if d.removeSlotWithRevision != nil {
		removeSlot = d.removeSlotWithRevision
	}
	activeRev, published, removeErr := removeSlot(harness, slotID)
	if !published {
		accountSlotError(w, removeErr)
		return
	}
	if activeRev > 0 {
		if revHost, ok := d.agents.(AgentAccountSlotRevisionHost); ok {
			_, _, _ = revHost.QueueHarnessAccountSlotAt(harness, wscred.DefaultAccountSlotID, activeRev)
		} else if host, ok := d.agents.(AgentAccountSlotHost); ok {
			_, _, _ = host.QueueHarnessAccountSlot(harness, wscred.DefaultAccountSlotID)
		}
	}
	if removeErr == nil && exists && slot.Managed && body.DeleteDir && slot.ConfigDir != "" {
		managedRoot := filepath.Join(filepath.Clean(d.dir), "slots", harness)
		if withinDir(slot.ConfigDir, managedRoot) {
			_ = wscred.CleanupSlotCredentials(harness, slot.ConfigDir)
			_ = os.RemoveAll(slot.ConfigDir)
		}
	}
	piSlotProviders.invalidateAll()
	d.notifyPiRuntimeChanged()
	if activeRev > 0 {
		d.refreshSupportChoices(harness)
	}
	d.accountChanged()
	if removeErr != nil {
		accountSlotError(w, removeErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) handleAccountSlotsRename(w http.ResponseWriter, r *http.Request) {
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	var body struct {
		Harness string `json:"harness"`
		SlotID  string `json:"slot_id"`
		Label   string `json:"label"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	harness := strings.TrimSpace(body.Harness)
	slotID := strings.TrimSpace(body.SlotID)
	if !wscred.SupportedSlotHarness(harness) || slotID == "" {
		accountError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	if err := d.accountSlots.UpdateSlotLabel(harness, slotID, body.Label); err != nil {
		accountSlotError(w, err)
		return
	}
	slot, ok := d.accountSlots.ResolveSlot(harness, slotID)
	if !ok {
		accountError(w, http.StatusNotFound, "account_slot_not_found")
		return
	}
	d.accountChanged()
	writeJSON(w, http.StatusOK, slot)
}

func (d *Daemon) handleAccountSlotsSwitch(w http.ResponseWriter, r *http.Request) {
	if d.accountSlots == nil {
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
		return
	}
	var body struct {
		Harness        string `json:"harness"`
		SlotID         string `json:"slot_id"`
		ConversationID string `json:"conversation_id"`
		Mode           string `json:"mode"`
	}
	if !accountBody(w, r, &body) {
		return
	}
	slotID := wscred.NormalizeAccountSlotID(body.SlotID)
	convID := strings.TrimSpace(body.ConversationID)
	mode := strings.TrimSpace(body.Mode)

	if convID != "" {
		host, ok := d.agents.(AgentAccountSlotHost)
		if !ok {
			accountError(w, http.StatusServiceUnavailable, "agent_host_unavailable")
			return
		}
		var (
			res AccountSlotSwitchResult
			err error
		)
		switch mode {
		case "", "queue":
			res, err = host.QueueConversationAccountSlot(convID, slotID)
		case "now":
			res, err = host.SwitchConversationAccountSlotNow(convID, slotID)
		default:
			accountError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		if err != nil {
			accountSlotHostError(w, err)
			return
		}
		d.notifyPiRuntimeChanged()
		d.accountChanged()
		if d.log != nil {
			target := res.AccountSlotID
			if res.PendingAccountSlotID != "" {
				target = res.PendingAccountSlotID
			}
			fmt.Fprintf(d.log, "dashboard: account slot switch conversation=%s slot_id=%s target_slot_id=%s mode=%s\n", convID, res.AccountSlotID, target, res.Mode)
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	// Harness-level switch (D13): update harness default slot atomically with a
	// durable revision AND fan out PendingAccountSlotID ordered by that revision
	// so concurrent requests can never apply an older switch over a newer one.
	harness := strings.TrimSpace(body.Harness)
	if !wscred.SupportedSlotHarness(harness) {
		accountError(w, http.StatusBadRequest, "account_slot_unsupported")
		return
	}
	setActive := d.accountSlots.SetActiveWithRevision
	if d.setActiveSlotWithRevision != nil {
		setActive = d.setActiveSlotWithRevision
	}
	rev, published, switchErr := setActive(harness, slotID)
	if !published {
		accountSlotError(w, switchErr)
		return
	}
	var (
		queued, skipped int
		fanErr          error
	)
	if revHost, ok := d.agents.(AgentAccountSlotRevisionHost); ok {
		queued, skipped, fanErr = revHost.QueueHarnessAccountSlotAt(harness, slotID, rev)
	} else if host, ok := d.agents.(AgentAccountSlotHost); ok {
		queued, skipped, fanErr = host.QueueHarnessAccountSlot(harness, slotID)
	}
	d.notifyPiRuntimeChanged()
	d.refreshSupportChoices(harness)
	d.accountChanged()
	if switchErr != nil {
		accountSlotError(w, switchErr)
		return
	}
	if fanErr != nil {
		accountSlotHostError(w, fanErr)
		return
	}
	if d.log != nil {
		fmt.Fprintf(d.log, "dashboard: account slot switch harness=%s slot_id=%s queued=%d skipped=%d\n", harness, slotID, queued, skipped)
	}
	writeJSON(w, http.StatusOK, AccountSlotSwitchResult{
		AccountSlotID: slotID,
		Mode:          "harness_default",
		QueuedCount:   queued,
		SkippedCount:  skipped,
	})
}

func accountSlotError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, wscred.ErrAccountSlotNotFound):
		accountError(w, http.StatusNotFound, "account_slot_not_found")
	case errors.Is(err, wscred.ErrAccountSlotExists):
		accountError(w, http.StatusConflict, "slot_exists")
	case errors.Is(err, wscred.ErrDefaultSlotImmutable):
		accountError(w, http.StatusBadRequest, "default_slot_immutable")
	case errors.Is(err, wscred.ErrInvalidAccountSlot):
		accountError(w, http.StatusBadRequest, "invalid_slot")
	default:
		accountError(w, http.StatusServiceUnavailable, "slot_registry_unavailable")
	}
}

func accountSlotHostError(w http.ResponseWriter, err error) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "conversation_busy"):
		accountError(w, http.StatusConflict, "conversation_busy")
	case strings.Contains(msg, "account_slot_not_found"):
		accountError(w, http.StatusNotFound, "account_slot_not_found")
	case strings.Contains(msg, "account_slot_unsupported"):
		accountError(w, http.StatusBadRequest, "account_slot_unsupported")
	case strings.Contains(msg, "ended"), strings.Contains(msg, "closed"), strings.Contains(msg, "handed off"):
		accountError(w, http.StatusConflict, "conversation_ended")
	case strings.Contains(msg, "unknown"):
		accountError(w, http.StatusNotFound, "conversation_not_found")
	default:
		accountError(w, http.StatusInternalServerError, "account_slot_switch_failed")
	}
}

func sameSlotPath(a, b string) bool {
	if samePath(a, b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(filepath.Clean(a))
	rb, errB := filepath.EvalSymlinks(filepath.Clean(b))
	if errA == nil && errB == nil {
		return samePath(ra, rb)
	}
	return false
}

func withinDir(path, root string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
