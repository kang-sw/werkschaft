package wsinbox

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

const heldEmptyNames = 32
const heldEmptyBytes = 64 << 10

// ProbeHeldEmpty proves a bounded inbox is empty of noninterrupt entries.
// Nil means unknown or occupied. The returned predicate cheaply revalidates
// the proof; callers must serialize their destructive action with inbox writers.
// Entry files are immutable, as for Names. Fresh directory timestamps are not
// trusted because another process may write within the same filesystem tick.
func ProbeHeldEmpty(dir string) func() bool {
	dir = filepath.Clean(dir)
	rev := Revision(dir)
	before, err := wsstate.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return func() bool {
			_, err := wsstate.Lstat(dir)
			return errors.Is(err, fs.ErrNotExist) && Revision(dir) == rev
		}
	}
	if err != nil || !before.IsDir() || !before.ModTime().Before(currentNamesTime().Add(-namesTrustAge)) {
		return nil
	}
	fresh := func() bool {
		after, err := wsstate.Lstat(dir)
		return err == nil && after.IsDir() && os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) && Revision(dir) == rev
	}
	d, err := wsstate.Open(dir)
	if err != nil {
		return nil
	}
	defer d.Close()
	opened, err := d.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return nil
	}
	budget := int64(heldEmptyBytes)
	for n := 0; n < heldEmptyNames; n++ {
		names, err := d.Readdirnames(1)
		if err == io.EOF && len(names) == 0 {
			if fresh() {
				return fresh
			}
			return nil
		}
		if err != nil || len(names) != 1 {
			return nil
		}
		path := filepath.Join(dir, names[0])
		info, err := wsstate.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if !entryNamePattern.MatchString(names[0]) {
			continue
		}
		if !info.Mode().IsRegular() || budget <= 0 || info.Size() > budget {
			return nil
		}
		f, err := wsstate.Open(path)
		if err != nil {
			return nil
		}
		opened, statErr := f.Stat()
		if statErr != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
			f.Close()
			return nil
		}
		raw, readErr := io.ReadAll(io.LimitReader(f, budget+1))
		closeErr := f.Close()
		budget -= int64(len(raw))
		if readErr != nil || closeErr != nil || budget < 0 {
			return nil
		}
		var e Entry
		if json.Unmarshal(raw, &e) != nil {
			return nil
		}
		e, err = provenCron(path, e)
		if err != nil || !e.Interrupt {
			return nil
		}
	}
	return nil // Reaching the name budget is uncertainty, even at exact EOF.
}
