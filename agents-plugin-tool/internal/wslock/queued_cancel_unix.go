//go:build darwin || linux

package wslock

import (
	"context"
	"os"
)

func renameQueueFile(ctx context.Context, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func withQueueGateOS(ctx context.Context, _ string, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}
