//go:build !linux

package wsholdergo

import "testing"

func runNativeStopGuardian(t *testing.T) bool    { return false }
func reapNativeDescendant(t *testing.T, pid int) {}
