//go:build !darwin && !linux && !windows

package wscodeindex

// isNetworkFS has no probe on this platform and accepts every directory.
func isNetworkFS(string) (bool, string, error) { return false, "", nil }
