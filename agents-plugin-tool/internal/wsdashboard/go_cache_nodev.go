//go:build !wsdev

package wsdashboard

// Release builds carry no local Go build cache pruner: these zero-size hooks
// keep the daemon's start and Close paths unchanged.

type devGoCacheOptions struct{}

type devGoCacheState struct{}

func (d *Daemon) prepareDevGoCache(string, devGoCacheOptions) {}

func (d *Daemon) startDevGoCache() {}

func (d *Daemon) waitDevGoCache() {}
