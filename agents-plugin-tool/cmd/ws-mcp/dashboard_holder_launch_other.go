//go:build !windows && !darwin

package main

import (
	"context"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"io"
)

func dashboardHolderLaunch(_ string, _ io.Writer, o wsholdergo.EnsureOptions) func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
	return o.PrepareLaunch
}

func dashboardShardLaunch(_ holderLaunch) holderLaunch {
	return nil
}
