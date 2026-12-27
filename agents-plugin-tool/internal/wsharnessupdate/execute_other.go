//go:build !windows

package wsharnessupdate

import (
	"context"
	"io"
)

// launchUpdate never runs an update child off Windows; Run refuses first.
func launchUpdate(context.Context, command, io.Writer) (int, error) { return -1, errUnsupported }

func sharingViolation(error) bool { return false }
