//go:build !windows && !linux

package wsholdergo

func prepareReaping() error { return nil }
func reapGroup(int) error   { return nil }
