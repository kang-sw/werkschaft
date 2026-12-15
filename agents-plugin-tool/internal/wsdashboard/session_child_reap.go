package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const childReapBudget = 256
const childReapDepth = 64
const childReapRetryCooldown = 12 * time.Hour

// prepareChildDetach reserves a private destination outside sessions. The
// caller may remove the empty wrapper when its atomic rename fails.
func prepareChildDetach(dir string) (string, error) {
	root := filepath.Join(dir, ".session-reap")
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return "", fmt.Errorf("invalid session reap root: %s", root)
	}
	if info.Mode().Perm() != 0700 {
		if err := os.Chmod(root, 0700); err != nil {
			return "", err
		}
	}
	wrapper, err := os.MkdirTemp(root, "child-")
	if err != nil {
		return "", err
	}
	return filepath.Join(wrapper, "session"), nil
}

func childReapOwned(name string) bool {
	suffix, ok := strings.CutPrefix(name, "child-")
	if !ok || suffix == "" {
		return false
	}
	for _, c := range suffix {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// reapDetachedChildren removes opaque blobs (storage type 5) in bounded serial
// passes. Successful deletes expose later entries on subsequent passes. A full
// budget of permanent failures cools down per wrapper. Handles never survive
// a pass; there are no background workers or retained traversal state.
func (d *Daemon) reapDetachedChildren(ctx context.Context, now time.Time) error {
	dir, remove := d.dir, d.childGC.remove
	if remove == nil {
		remove = os.Remove
	}
	entries, removals := childReapBudget, childReapBudget
	var problems []error
	successes := 0
	nextRetry := make(map[string]time.Time)
	rootListed := false
	defer func() {
		// An incomplete listing cannot prove unseen wrappers disappeared.
		// Encountered cooldowns and failures take priority within the cap.
		if !rootListed {
			for name, deadline := range d.childGC.reapRetry {
				if len(nextRetry) >= childReapBudget {
					break
				}
				if _, seen := nextRetry[name]; !seen && now.Before(deadline) {
					nextRetry[name] = deadline
				}
			}
		}
		d.childGC.reapRetry = nextRetry
	}()
	var walk func(string, int, bool) bool
	walk = func(path string, depth int, root bool) bool {
		if ctx.Err() != nil || removals <= 0 {
			return false
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			if root {
				rootListed = true
			}
			return true
		}
		if err != nil {
			problems = append(problems, err)
			return false
		}
		if root && (!info.IsDir() || info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0) {
			problems = append(problems, fmt.Errorf("invalid session reap root: %s", path))
			return false
		}
		if info.IsDir() && info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
			if depth >= childReapDepth {
				problems = append(problems, fmt.Errorf("session reap depth exceeded: %s", path))
				return false
			}
			f, err := os.Open(path)
			if err != nil {
				problems = append(problems, err)
				return false
			}
			defer f.Close() // Also closes early error paths.
			opened, err := f.Stat()
			if err != nil || !os.SameFile(info, opened) {
				if err != nil {
					problems = append(problems, err)
				}
				return false
			}
			complete, childrenGone := false, true
			for entries > 0 && removals > 0 && ctx.Err() == nil {
				names, readErr := f.Readdirnames(1)
				entries -= len(names)
				for _, name := range names {
					if ctx.Err() != nil || removals <= 0 {
						break
					}
					if root && !childReapOwned(name) {
						continue
					}
					if root {
						if deadline := d.childGC.reapRetry[name]; now.Before(deadline) {
							nextRetry[name] = deadline
							continue
						}
					}
					child := filepath.Join(path, name)
					if root {
						owned, statErr := os.Lstat(child)
						if statErr != nil || !owned.IsDir() || owned.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
							continue
						}
					}
					beforeSuccess, beforeProblems := successes, len(problems)
					if !walk(child, depth+1, false) {
						childrenGone = false
					}
					// Only actual failures with no successful removal cool down.
					// Budget exhaustion and cancellation alone must remain eligible.
					if root && successes == beforeSuccess && len(problems) > beforeProblems && ctx.Err() == nil {
						nextRetry[name] = now.Add(childReapRetryCooldown)
					}
				}
				if readErr != nil {
					complete = readErr == io.EOF
					if readErr != io.EOF {
						problems = append(problems, readErr)
					}
					break
				}
				if len(names) == 0 {
					break
				}
			}
			if err := f.Close(); err != nil {
				problems = append(problems, err)
				return false
			}
			if root {
				rootListed = complete
			}
			if !complete || !childrenGone {
				return false
			}
		}
		if root || ctx.Err() != nil || removals <= 0 {
			return false
		}
		current, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return true
		}
		if err != nil {
			problems = append(problems, err)
			return false
		}
		if !os.SameFile(info, current) {
			return false
		}
		removals--
		if err := remove(path); err != nil {
			if !os.IsNotExist(err) {
				problems = append(problems, err)
				return false
			}
		} else {
			successes++
		}
		return true
	}
	walk(filepath.Join(dir, ".session-reap"), 0, true)
	if err := ctx.Err(); err != nil {
		problems = append(problems, err)
	}
	return errors.Join(problems...)
}
