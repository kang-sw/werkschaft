package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"golang.org/x/sys/windows"
)

func dashboardHolderLaunch(dir string, logw io.Writer, o wsholdergo.EnsureOptions) func(context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
	if o.PrepareLaunch != nil {
		return o.PrepareLaunch
	}
	return func(ctx context.Context) (wsholdergo.ExecutableIdentity, func(), error) {
		path, release, err := wsdashboard.PrepareHolderLaunch(ctx, dir, o.Executable.Path, o.Executable.Hash, logw)
		return wsholdergo.ExecutableIdentity{Path: path, Hash: o.Executable.Hash}, release, err
	}
}

func dashboardShardLaunch(prepare holderLaunch) holderLaunch {
	if prepare == nil {
		return nil
	}
	c := &shardLaunchCache{
		prepare: prepare,
		pin:     pinShardExecutable,
		readGuard: func(ctx context.Context, path string) (func(), error) {
			return wsdashboard.AcquirePublisherReader(ctx, filepath.Dir(path))
		},
	}
	return c.launch
}

// pinShardExecutable opens path once with GENERIC_READ and FILE_SHARE_READ
// only, denying concurrent writes, renames, or deletes until the returned
// handle is closed. Symlinks and other reparse points are rejected on the
// opened handle without a second path traversal.
func pinShardExecutable(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(shardExecutableOpenPath(path))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := windows.CreateFile(
		name,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	pinned := false
	defer func() {
		if !pinned {
			_ = windows.CloseHandle(h)
		}
	}()

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	kind, err := windows.GetFileType(h)
	if err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	if kind != windows.FILE_TYPE_DISK || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		return nil, &os.PathError{Op: "open", Path: path, Err: windows.ERROR_CANT_ACCESS_FILE}
	}
	f := os.NewFile(uintptr(h), path)
	if f == nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: windows.ERROR_INVALID_HANDLE}
	}
	pinned = true
	return f, nil
}

func shardExecutableOpenPath(path string) string {
	if len(path) < 248 || strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) || strings.HasPrefix(path, `\??\`) || !filepath.IsAbs(path) {
		return path
	}
	path = filepath.Clean(path)
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}
