//go:build unix && !linux && !darwin

package mcp

import "errors"

func studioRenameNoReplace(from int, source string, to int, target string) error {
	return errors.ErrUnsupported
}
