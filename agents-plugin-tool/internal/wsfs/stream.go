package wsfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// OpenRead pins the classified path's parent and checks the actual regular-file
// handle against Protection. It uses the same boundary as ClassifyWrite; callers
// admitting read grants must project them into ExtraWriteRoots for this operation.
// The caller owns the returned handle.
func (f *Files) OpenRead(path string) (*os.File, error) {
	target, protection, err := f.pinForWrite(path)
	if err != nil {
		return nil, err
	}
	defer target.close()
	if len(target.missing) != 0 {
		return nil, os.ErrNotExist
	}
	file, err := openMutationFile(target.parent, filepath.Base(target.path), os.O_RDONLY)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("stream input is not a regular file")
	}
	if err == nil && protection != nil {
		err = protection.CheckOpened(file, info)
	}
	if err == nil {
		err = target.checkParent()
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// WriteStream fills a staged replacement under pinned directory handles, then
// publishes it atomically. It never buffers or hashes the previous contents.
// beforePublish must recheck live authority and the originally admitted target;
// its optional release holds that authority only until publication completes.
// It is called after fill, so no permission lock spans network reads.
// This is an explicit non-journaled blob operation: RecordMutation is refused.
// Existing Write/Edit intent and undo behavior is unchanged.
func (f *Files) WriteStream(ctx context.Context, path string, fill func(io.Writer) error, beforePublish func() (func(), error)) (int64, error) {
	if fill == nil || beforePublish == nil {
		return 0, errors.New("stream fill and publication authorization are required")
	}
	if f.RecordMutation != nil {
		return 0, errors.New("stream writes do not support mutation journals")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	target, protection, err := f.pinForWrite(path)
	if err != nil {
		return 0, err
	}
	defer target.close()
	var prior fileSnapshot
	if len(target.missing) == 0 {
		file, openErr := openMutationFile(target.parent, filepath.Base(target.path), os.O_RDONLY)
		if openErr == nil {
			info, statErr := file.Stat()
			if statErr == nil && !info.Mode().IsRegular() {
				statErr = errors.New("stream output is not a regular file")
			}
			if statErr == nil && protection != nil {
				statErr = protection.CheckOpened(file, info)
			}
			file.Close()
			if statErr != nil {
				return 0, statErr
			}
			prior.info = info
		} else if !errors.Is(openErr, os.ErrNotExist) {
			return 0, openErr
		}
	}
	var count streamCounter
	err = target.commitReplacementStream(ctx, prior, func(w io.Writer) error {
		count.Writer = w
		return fill(&count)
	}, protection, nil, func() (FileProtection, func(), error) {
		release, err := beforePublish()
		if err != nil {
			return nil, release, err
		}
		if err := ctx.Err(); err != nil {
			return nil, release, err
		}
		canonical, err := f.writable(path, nil)
		if err != nil || canonical != target.path {
			if err == nil {
				err = fmt.Errorf("stream target changed before publication")
			}
			return nil, release, err
		}
		var fresh FileProtection
		if f.Protection != nil {
			fresh = f.Protection()
		}
		return fresh, release, nil
	})
	if err != nil {
		return 0, err
	}
	if f.Written != nil {
		var previous int64
		if prior.info != nil {
			previous = prior.info.Size()
		}
		f.Written(target.path, count.n-previous)
	}
	return count.n, nil
}

type streamCounter struct {
	io.Writer
	n int64
}

func (w *streamCounter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.n += int64(n)
	return n, err
}
