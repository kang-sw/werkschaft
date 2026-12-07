package main

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockhistory"
)

func openLockHistory(dir string, daemon *wsdashboard.Daemon, logw io.Writer) *wslockhistory.Store {
	h, err := wslockhistory.Open(filepath.Join(dir, wslockhistory.StoreName), wslockhistory.WithOnChange(daemon.LockHistoryChanged))
	if err != nil {
		fmt.Fprintf(logw, "dashboard: execution history unavailable: %v\n", err)
		return nil
	}
	daemon.SetLockHistory(h)
	return h
}
