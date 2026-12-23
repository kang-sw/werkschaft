//go:build !darwin && !linux && !windows

package wsproctree

import (
	"context"
	"os"
)

type unsupportedCutoverBackend struct{}

const cutoverExitedParentOK = false

func newProductionCutoverBackend() CutoverBackend { return unsupportedCutoverBackend{} }

func (unsupportedCutoverBackend) SelfPID() int { return os.Getpid() }

func (unsupportedCutoverBackend) CurrentUser(ctx context.Context) (string, error) {
	return "", ErrUnsupported
}

func (unsupportedCutoverBackend) List(ctx context.Context) ([]ProcInfo, error) {
	return nil, ErrUnsupported
}

func (unsupportedCutoverBackend) Inspect(ctx context.Context, pid int) (ProcInfo, bool, error) {
	return ProcInfo{}, false, ErrUnsupported
}

func (unsupportedCutoverBackend) Terminate(ctx context.Context, p ProcInfo, force bool) error {
	return ErrUnsupported
}
