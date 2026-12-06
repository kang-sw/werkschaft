package wsremote

// AccountMemberError protects the account's sole serve credential.
type AccountMemberError struct{}

func (*AccountMemberError) Error() string { return "leave the account first" }
func accountCredentialGuard(state string) error {
	if state == "member" || state == "enrolling" {
		return &AccountMemberError{}
	}
	return nil
}
func (m *AccountManager) markSharedBootstrapInstalled(token string) error {
	m.op.Lock()
	defer m.op.Unlock()
	a := m.opts.Store.accountState()
	if a.BootstrapToken != token {
		return &AccountMemberError{}
	}
	a.BootstrapInstalled = true
	return m.save(a, nil)
}
