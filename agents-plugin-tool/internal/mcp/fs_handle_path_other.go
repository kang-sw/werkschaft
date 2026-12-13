//go:build !darwin && !linux && !windows

package mcp

import "os"

// fsHandlePath reports no handle path where the platform offers no portable
// query; the resolved-spelling checks still apply.
func fsHandlePath(*os.File) (string, bool) { return "", false }
