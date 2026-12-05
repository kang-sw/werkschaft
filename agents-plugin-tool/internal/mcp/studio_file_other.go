//go:build !unix && !windows

package mcp

import "errors"

func studioFileDelete(root, relative string) error { return errors.ErrUnsupported }
func studioFileRename(root, fromRel, toRel string, overwrite bool) error {
	return errors.ErrUnsupported
}
