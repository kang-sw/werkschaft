//go:build !linux

package wsholdergo

import "testing"

func runPTYGuardian(t *testing.T) bool        { return false }
func reapPTYDescendant(t *testing.T, pid int) {}
