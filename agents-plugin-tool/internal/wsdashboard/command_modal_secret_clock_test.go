package wsdashboard

// FreezeCommandModalSecretClock keeps warm browser authentication inside its
// revalidation window. Install before serving, including fixture restarts.
func FreezeCommandModalSecretClock(d *Daemon) {
	d.tokenMu.Lock()
	defer d.tokenMu.Unlock()
	useSecretClock(d)
}
