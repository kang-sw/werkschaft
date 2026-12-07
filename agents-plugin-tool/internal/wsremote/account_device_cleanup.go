package wsremote

// deletePairedDevice runs on the bridge actor, after relay revocation succeeds.
// Pairing and transport admission read devices from the store; added account
// devices therefore use the existing online event and directory snapshot path.
func (b *Bridge) deletePairedDevice(d PairedDevice) error {
	if err := b.opts.Mailbox.RevokeClient(d.DeviceID); err != nil {
		return err
	}
	rows, err := b.opts.Mailbox.ListPendingOutbox(d.DeviceID, 0)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := b.opts.Mailbox.AckOutbox(row.Seq); err != nil {
			return err
		}
		delete(b.retries, row.Seq)
		delete(b.pushed, row.Seq)
	}
	if err := b.opts.Store.DeleteDevice(d.DeviceID); err != nil {
		return err
	}
	b.dropPushCooldown(d.SlotID)
	b.mu.Lock()
	delete(b.online, d.SlotID)
	b.mu.Unlock()
	for key, flight := range b.flights {
		if flight.row.ClientID == d.DeviceID {
			delete(b.flights, key)
		}
	}
	return nil
}
