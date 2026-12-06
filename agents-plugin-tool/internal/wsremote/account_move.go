package wsremote

import (
	"context"

	account "github.com/kang-sw/devenv/internal/wsremoteaccount"
)

// Move retains the old relay before entering the ordinary enrollment protocol.
// Approval and verified activation use the existing account machinery.
func (m *AccountManager) Move(ctx context.Context, relayURL, hostLabel string) (err error) {
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err); m.signal() }()
	if _, err = ValidateRelayURL(relayURL); err != nil {
		return &account.Error{Code: "invalid_record"}
	}
	if relayOrigin(relayURL) == relayOrigin(m.opts.Store.ServeConfig().RelayURL) {
		return &account.Error{Code: "move_not_available"}
	}
	if err = m.opts.Store.beginRelayMove(); err != nil {
		return err
	}
	if hostLabel == "" {
		hostLabel = m.opts.Store.HostIdentity().HostName
	}
	return m.enrollLocked(ctx, relayURL, hostLabel)
}

func (m *AccountManager) reconcileMigrationLocked(ctx context.Context) error {
	if m.opts.Store.accountState().State != "member" || m.opts.Store.legacy().RelayURL == "" {
		return nil
	}
	c, err := m.memberClient()
	if err != nil {
		return err
	}
	for _, d := range m.opts.Store.ListDevices() {
		if !hostScopedSlot(d.SlotID) {
			continue
		}
		if err = c.ImportSlot(ctx, d.SlotID, SlotTokenHash(d.SlotToken)); err != nil && accountErrorCode(err) != "slot_exists" {
			return err
		}
	}
	if m.opts.OnMigration != nil {
		return m.opts.OnMigration(ctx)
	}
	return nil
}

type LegacyRelayDeleteResult struct {
	Deleted        bool              `json:"deleted"`
	RemovedDevices []MigrationDevice `json:"removed_devices"`
}

// DeleteLegacyRelay removes only the unmoved host-scoped devices. Failed remote
// cleanup keeps the migration row so a retry can complete the same operation.
func (b *Bridge) DeleteLegacyRelay(ctx context.Context) (out LegacyRelayDeleteResult, err error) {
	m := b.account
	m.op.Lock()
	defer m.op.Unlock()
	defer func() { m.publish(err) }()
	if b.opts.Store.accountState().State != "member" {
		return out, &account.Error{Code: "not_member"}
	}
	view := b.opts.Store.migrationStatus()
	if view == nil {
		return LegacyRelayDeleteResult{true, []MigrationDevice{}}, nil
	}
	meta := b.opts.Store.CFDeployMetadata()
	if ownedLegacyRelay(b.opts.Store.HostIdentity().HostID, meta, view.LegacyRelayURL) {
		// Teardown's callback is deliberately metadata-only. ResetAfterCFTeardown
		// would operate on the active ACCOUNT ServeConfig after a move.
		if err = b.deploy.Teardown(ctx, meta.AccountID, func(context.Context) error {
			return b.opts.Store.ClearCFDeployMetadata()
		}); err != nil {
			return out, err
		}
	}
	c, err := m.memberClient()
	if err != nil {
		return out, err
	}
	out.RemovedDevices = []MigrationDevice{}
	for _, device := range view.Unmoved {
		// Account transport activity may have moved a slot while deletion ran.
		// The actor rechecks that state before revocation and device removal.
		err = b.call(ctx, func() error {
			if b.opts.Store.legacy().RelayURL != view.LegacyRelayURL {
				return nil
			}
			if b.opts.Store.slotMoved(device.SlotID) {
				return nil
			}
			d, ok := b.opts.Store.Device(device.DeviceID)
			if !ok {
				return nil
			}
			if e := revokeSlotIfPresent(ctx, c.relay, d.SlotID); e != nil {
				return e
			}
			if e := b.deletePairedDevice(d); e != nil {
				return e
			}
			out.RemovedDevices = append(out.RemovedDevices, device)
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	err = b.call(ctx, func() error {
		if e := b.opts.Store.endRelayMove(); e != nil {
			return e
		}
		b.closeLegacyRemote()
		return nil
	})
	out.Deleted = err == nil
	return out, err
}

func ownedLegacyRelay(hostID string, meta CFDeployMetadata, relayURL string) bool {
	if meta.WorkerName != CFWorkerName(hostID) || meta.AccountID == "" {
		return false
	}
	deployed := deployedCFURL(relayURL, meta.WorkerName)
	return deployed != "" && relayOrigin(deployed) == relayOrigin(relayURL)
}
