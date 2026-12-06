package mcp

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func openStudioImageRoot(path string) (*os.File, error) {
	return studioOpenDirAt(nil, path)
}

// NT handle-relative opens refuse reparse points throughout the walk.
func openConfinedStudioFile(root *os.File, relative string) (*os.File, error) {
	if !filepath.IsLocal(relative) || relative == "." || strings.Contains(relative, ":") {
		return nil, os.ErrInvalid
	}
	parts := strings.FieldsFunc(relative, func(r rune) bool { return r == '/' || r == '\\' })
	parent := root
	for i, part := range parts {
		if part == "." || part == ".." {
			if parent != root {
				parent.Close()
			}
			return nil, os.ErrInvalid
		}
		var next *os.File
		var err error
		if i < len(parts)-1 {
			next, err = studioOpenDirAt(parent, part)
		} else {
			next, err = studioOpenAt(parent, part, windows.GENERIC_READ, windows.FILE_NON_DIRECTORY_FILE, windows.FILE_OPEN)
		}
		if parent != root {
			parent.Close()
		}
		if err != nil {
			return nil, err
		}
		parent = next
	}
	return parent, nil
}
