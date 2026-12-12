//go:build !windows

package main

func timeoutReloadPIDAlive(pid int) bool { return lockPIDAlive(pid) }
