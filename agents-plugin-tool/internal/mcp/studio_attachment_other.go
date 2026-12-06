//go:build !unix && !windows

package mcp

import (
	"errors"
	"os"
)

func openStudioImageRoot(path string) (*os.File, error) { return nil, errors.ErrUnsupported }
func openConfinedStudioFile(root *os.File, relative string) (*os.File, error) {
	return nil, errors.ErrUnsupported
}
