package wsagent

import (
	"errors"
	"fmt"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// workflow_settings.go changes a lead's own workflow overrides mid-session.
// The override write and the rotation it needs are one step on the
// conversation loop: a refusal after a write restores what the session held,
// so no override survives without its rotation.

// workflowSettingsRequest is the POST workflow-settings body. An absent field
// leaves its setting alone and "" clears the session override.
type workflowSettingsRequest struct {
	workflowModeRequest
	workflowPreferSubagentRequest
}

// workflowOverrideChange is one requested override write (value "" clears it)
// with the session's own prior entry, captured before anything is written.
type workflowOverrideChange struct {
	item, value string
	prior       string
	hadPrior    bool
}

func (p workflowSettingsRequest) changes() ([]workflowOverrideChange, error) {
	var out []workflowOverrideChange
	if len(p.WorkflowMode) != 0 {
		mode, err := p.workflowMode()
		if err != nil {
			return nil, err
		}
		out = append(out, workflowOverrideChange{item: wsconfig.ItemWorkflowMode, value: mode})
	}
	if len(p.WorkflowPreferSubagent) != 0 {
		posture, err := p.workflowPreferSubagent()
		if err != nil {
			return nil, err
		}
		out = append(out, workflowOverrideChange{item: wsconfig.ItemWorkflowPreferSubagent, value: posture})
	}
	if len(out) == 0 {
		return nil, badRequest("workflow-settings requires workflow_mode or workflow_prefer_subagent")
	}
	return out, nil
}

// workflowSettingsResult is the success body; each member answers only a
// field the request carried.
type workflowSettingsResult struct {
	OK                     bool                        `json:"ok"`
	WorkflowMode           *workflowSettingsModeResult `json:"workflow_mode,omitempty"`
	WorkflowPreferSubagent string                      `json:"workflow_prefer_subagent,omitempty"`
}

// workflowSettingsModeResult is workflowModeApplyResult without its ok flag.
type workflowSettingsModeResult struct {
	Status   string `json:"status"`
	FromMode string `json:"from_mode,omitempty"`
	ToMode   string `json:"to_mode,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

// changeWorkflowSettings writes a lead's workflow overrides and, for a mode
// change on a started lead, queues the rotation that installs it.
func (r *Runner) changeWorkflowSettings(id string, changes []workflowOverrideChange) (workflowSettingsResult, error) {
	c, err := r.open(id)
	if err != nil {
		return workflowSettingsResult{}, err
	}
	var (
		out    workflowSettingsResult
		retErr error
	)
	if !c.do(func() { out, retErr = c.changeWorkflowSettings(changes) }) {
		if c.isParkedOut() {
			return r.changeWorkflowSettings(id, changes)
		}
		return workflowSettingsResult{}, endedError(c.record())
	}
	if retErr != nil {
		return workflowSettingsResult{}, retErr
	}
	return out, nil
}

// changeWorkflowSettings runs on the conversation loop.
func (c *conv) changeWorkflowSettings(changes []workflowOverrideChange) (workflowSettingsResult, error) {
	rec := c.record()
	var setsMode, setsPosture bool
	for _, change := range changes {
		setsMode = setsMode || change.item == wsconfig.ItemWorkflowMode
		setsPosture = setsPosture || change.item == wsconfig.ItemWorkflowPreferSubagent
	}
	if err := c.workflowWriteAdmission(rec, "workflow settings", setsMode); err != nil {
		return workflowSettingsResult{}, err
	}
	if setsMode && (c.boardRoute.Load() != nil || c.boardReplace.Load() != nil) {
		return workflowSettingsResult{}, ErrConversationBusy
	}
	store := c.r.sessionOverrides()
	if store == nil {
		return workflowSettingsResult{}, errors.New("workflow settings require a key store that reads and restores a session's own overrides")
	}
	for i := range changes {
		changes[i].prior, changes[i].hadPrior = store.OwnOverride(rec.WSKey, changes[i].item)
	}
	written, err := writeWorkflowOverrides(store, rec.WSKey, changes)
	var out workflowSettingsResult
	if err == nil {
		out, err = c.settleWorkflowSettings(rec, setsMode, setsPosture)
	}
	if err != nil {
		if restoreErr := restoreWorkflowOverrides(store, rec.WSKey, written); restoreErr != nil {
			// The refusal's own status would claim nothing changed, so its
			// request error is flattened into a plain server error.
			err = fmt.Errorf("%v; the previous session overrides could not be restored: %v", err, restoreErr)
		}
	}
	if len(written) > 0 {
		// This write path raises no config-change notification. The refresh
		// also follows a rollback, since a concurrent reader may have settled
		// on the value that was just withdrawn. RefreshWorkflowModes only
		// enqueues; settling here makes the next State read current.
		c.refreshAmbient()
		c.r.RefreshWorkflowModes()
		c.refreshWorkflowModeState()
	}
	return out, err
}

// settleWorkflowSettings answers for overrides already written, queueing the
// mode rotation last so that nothing after it can fail.
func (c *conv) settleWorkflowSettings(rec Record, setsMode, setsPosture bool) (workflowSettingsResult, error) {
	out := workflowSettingsResult{OK: true}
	if setsPosture {
		posture, err := c.r.effectiveDelegationPosture(c.r.workflowModeConfigOptions(rec), rec.WSKey)
		if err != nil {
			return workflowSettingsResult{}, err
		}
		out.WorkflowPreferSubagent = posture
	}
	if !setsMode {
		return out, nil
	}
	effective := string(c.r.resolveWorkflowMode(rec).EffectiveID)
	if workflowModeNeverStarted(rec) {
		// Nothing to rotate: the first launch captures the mode fresh.
		out.WorkflowMode = &workflowSettingsModeResult{Status: "already_applied", Mode: effective}
		return out, nil
	}
	applied, err := c.applyWorkflowMode(effective, true)
	if err != nil {
		return workflowSettingsResult{}, err
	}
	out.WorkflowMode = &workflowSettingsModeResult{Status: applied.Status, FromMode: applied.FromMode, ToMode: applied.ToMode, Mode: applied.Mode}
	return out, nil
}

// writeWorkflowOverrides applies changes in order, stopping at the first
// failure, and returns the ones that need restoring if the request fails.
func writeWorkflowOverrides(store sessionOverrideStore, key string, changes []workflowOverrideChange) ([]workflowOverrideChange, error) {
	for i, change := range changes {
		err := putWorkflowOverride(store, key, change.item, change.value, change.value != "")
		if err == nil {
			continue
		}
		written := changes[:i]
		if now, has := store.OwnOverride(key, change.item); now != change.prior || has != change.hadPrior {
			// The failed write still took effect.
			written = changes[:i+1]
		}
		return written, fmt.Errorf("persist %s override: %w", change.item, err)
	}
	return changes, nil
}

// restoreWorkflowOverrides puts every own entry back, newest first. An entry
// the session did not hold is deleted, so an inherited value never becomes
// its own.
func restoreWorkflowOverrides(store sessionOverrideStore, key string, written []workflowOverrideChange) error {
	var err error
	for i := len(written) - 1; i >= 0; i-- {
		err = errors.Join(err, putWorkflowOverride(store, key, written[i].item, written[i].prior, written[i].hadPrior))
	}
	return err
}

func putWorkflowOverride(store sessionOverrideStore, key, item, value string, present bool) error {
	if present {
		return store.SetOverride(key, item, value)
	}
	return store.DeleteOverride(key, item)
}
