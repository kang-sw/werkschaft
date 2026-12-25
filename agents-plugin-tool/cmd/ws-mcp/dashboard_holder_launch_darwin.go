package main

import (
	"context"
	"io"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
)

// dashboardHolderLaunch keeps holders on the canonical single-link
// <dir>/bin/ws-mcp-dashboard path, restoring it from the retained twin when a
// foreign build overwrote it. Injected PrepareLaunch options win.
func dashboardHolderLaunch(dir string, logw io.Writer, o wsholdergo.EnsureOptions) func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
	if o.PrepareLaunch != nil {
		return o.PrepareLaunch
	}
	return func(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
		path, release, err := wsdashboard.PrepareHolderLaunch(ctx, dir, o.Executable.Path, o.Executable.Hash, logw)
		return wsholdergo.ExecutableIdentity{Path: path, Hash: o.Executable.Hash}, release, err
	}
}

// dashboardShardLaunch stays nil: POSIX rename leaves running inodes intact,
// so Shard launches share PrepareLaunch without handle pinning.
func dashboardShardLaunch(_ holderLaunch) holderLaunch {
	return nil
}
