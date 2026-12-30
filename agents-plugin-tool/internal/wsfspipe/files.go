package wsfspipe

import (
	"context"
	"errors"
	"io/fs"
	"strings"
)

const (
	filesDepthLimit = 128
	filesEntryLimit = 65536
)

// All filesystem effects belong to VFS. These limits also bound synthetic VFS
// implementations and path growth independently of the invocation's I/O meter.
type filesWork struct{ entries, bytes int }

func (w *filesWork) charge(ctx context.Context, budget Budget, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(path) > maxWordBytes || w.entries >= filesEntryLimit || len(path)+64 > MaxInput-w.bytes {
		budget.Fail("files_traversal_limit")
		return errors.New("file traversal exceeds limit")
	}
	w.entries++
	w.bytes += len(path) + 64
	return nil
}

func filesChild(base, name string) (string, error) {
	// ReadDir supplies a single component. Backslash is a literal Unix name;
	// Windows separator validation is already owned by the VFS.
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		return "", fs.ErrInvalid
	}
	if len(base)+len(name)+1 > maxWordBytes {
		return "", errors.New("file path exceeds limit")
	}
	return shellPathAppend(base, name), nil
}

func filesType(mode fs.FileMode) string {
	switch {
	case mode&fs.ModeSymlink != 0:
		return "symbolic link"
	case mode.IsDir():
		return "directory"
	case mode.IsRegular():
		return "regular file"
	default:
		return "special file"
	}
}
