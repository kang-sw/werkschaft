//go:build !linux && !windows && !darwin

package wslock

func machineIdentity() string { return "" }
