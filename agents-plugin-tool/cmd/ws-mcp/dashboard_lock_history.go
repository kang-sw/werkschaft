package main

import (
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockhistory"
)

// registerLockHistory leaves historical SQLite loading to the first consumer.
func registerLockHistory(dir string, daemon *wsdashboard.Daemon) {
	daemon.SetLockHistoryOpener(func() (*wslockhistory.Store, error) {
		return wslockhistory.Open(filepath.Join(dir, wslockhistory.StoreName), wslockhistory.WithOnChange(daemon.LockHistoryChanged))
	})
}
