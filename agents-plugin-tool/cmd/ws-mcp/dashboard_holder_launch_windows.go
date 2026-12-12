package main

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"io"
)

func dashboardHolderLaunch(dir string, logw io.Writer, o wsholdergo.EnsureOptions) func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
	if o.PrepareLaunch != nil {
		return o.PrepareLaunch
	}
	return func(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
		path, release, err := wsdashboard.PrepareHolderLaunch(ctx, dir, o.Executable.Path, o.Executable.Hash, logw)
		return wsholdergo.ExecutableIdentity{Path: path, Hash: o.Executable.Hash}, release, err
	}
}
