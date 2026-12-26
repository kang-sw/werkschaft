//go:build browser

package wsdashboard

import "testing"

// BindBrowserShellServices lets external-package browser tests bind the alert
// history and lock services the built shell reads on first wake.
func BindBrowserShellServices(t *testing.T, d *Daemon) {
	t.Helper()
	bindGalleryShellServices(t, d)
}
