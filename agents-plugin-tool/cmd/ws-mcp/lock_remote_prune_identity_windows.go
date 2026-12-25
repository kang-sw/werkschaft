//go:build windows

package main

import "github.com/kang-sw/devenv/internal/wsgocache"

// remotePruneLongPath is the long-path mapping identity capture applies before
// its raw CreateFile call; see wsgocache.LongPath.
func remotePruneLongPath(path string) string { return wsgocache.LongPath(path) }
