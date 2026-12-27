//go:build !windows

package main

import "github.com/kang-sw/devenv/internal/wsgocache"

// errRemotePruneNoIdentity reports a FileInfo without a *syscall.Stat_t.
var errRemotePruneNoIdentity = wsgocache.ErrNoIdentity
