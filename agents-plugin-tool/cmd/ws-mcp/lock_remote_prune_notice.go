package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remotePruneNoticeLimit = 8000

// Type-5 bounded interprocess diagnostic, replaced atomically under the sweep
// lock. No expiry: an idle host must not lose its last unresolved failure.
type remotePruneNotice struct {
	Timestamp      time.Time `json:"timestamp"`
	SweepID        string    `json:"sweep_id"`
	ReclaimedBytes int64     `json:"reclaimed_bytes"`
	Failure        string    `json:"failure"`
}

// Sweep-local accounting is independent of eviction policy and can also charge
// future managed-cache passes. Planned renames are never charged here.
type remotePruneAccounting struct {
	ReclaimedBytes int64
	// An admission skip is successful best effort for callers, but cannot
	// resolve a previous workspace warning.
	Skipped bool
}

func (a *remotePruneAccounting) removed(bytes int64) {
	if a != nil && bytes > 0 {
		a.ReclaimedBytes = remoteSaturatingBytes(a.ReclaimedBytes, bytes)
	}
}

func remoteReadPruneNotice(root string) (remotePruneNotice, error) {
	var notice remotePruneNotice
	if err := remotePruneSafeRoot(root); err != nil {
		return notice, err
	}
	path := filepath.Join(root, ".ws-prune-notice")
	info, id, err := remotePruneLstatIdentity(path)
	if err != nil {
		return notice, err
	}
	if !info.Mode().IsRegular() || wslockremote.IsReparsePoint(path, info) || info.Size() > remotePruneNoticeLimit {
		return notice, fmt.Errorf("unsafe prune notice")
	}
	// Pin the handle and verify both its regular-file type and the eager
	// no-follow pathname identity before reading any content. Readers take
	// no lock, so concurrent admissions can each report the prior sweep.
	f, err := os.Open(path)
	if err != nil {
		return notice, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return notice, err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return notice, err
	}
	if !opened.Mode().IsRegular() || !current.Mode().IsRegular() ||
		wslockremote.IsReparsePoint(path, current) ||
		!remotePruneSameIdentity(path, current, id) {
		return notice, fmt.Errorf("unsafe prune notice identity")
	}
	raw, err := io.ReadAll(io.LimitReader(f, remotePruneNoticeLimit+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil || len(raw) > remotePruneNoticeLimit {
		return notice, fmt.Errorf("invalid prune notice size or read: %v (close: %v)", err, closeErr)
	}
	// Windows Lstat loads its file ID lazily using a share-mode-zero
	// handle. Compare only after closing our reader; opened came from
	// f.Stat and already contains the actual opened handle's identity.
	if !os.SameFile(opened, current) {
		return notice, fmt.Errorf("unsafe prune notice opened identity")
	}
	if err := remotePruneSafeRoot(root); err != nil {
		return notice, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return notice, fmt.Errorf("empty prune notice")
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		if err := json.Unmarshal(raw, &notice); err != nil {
			return notice, err
		}
		if notice.Timestamp.IsZero() || notice.SweepID == "" || notice.Failure == "" || notice.ReclaimedBytes < 0 {
			return notice, fmt.Errorf("invalid prune notice metadata")
		}
		return notice, nil
	}
	// The legacy writer recorded RFC3339 followed by "prune notice: ...".
	// Preserve that timestamp; older unstructured diagnostics use file mtime.
	notice.Timestamp = info.ModTime().UTC()
	notice.SweepID = "legacy"
	notice.Failure = strings.TrimSpace(string(raw))
	if at, rest, ok := strings.Cut(notice.Failure, " "); ok {
		if stamp, err := time.Parse(time.RFC3339, at); err == nil {
			notice.Timestamp = stamp
			notice.Failure = rest
		}
	}
	return notice, nil
}

func remotePriorPruneNotice(root string) string {
	notice, err := remoteReadPruneNotice(root)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s prior prune notice: sweep %s reclaimed_bytes=%d: %s",
		notice.Timestamp.UTC().Format(time.RFC3339Nano), notice.SweepID, notice.ReclaimedBytes, notice.Failure)
}

// A retained warning/failure shortens both gates to 15m. Clean success has no
// notice and keeps the existing hour. Reading is bounded and never waits for a
// prune process or takes its lock.
func remotePruneRecent(root string, now time.Time) (bool, error) {
	info, err := os.Lstat(filepath.Join(root, ".ws-prune-last"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || wslockremote.IsReparsePoint(filepath.Join(root, ".ws-prune-last"), info) {
		return false, fmt.Errorf("unsafe prune timestamp")
	}
	spacing := time.Hour
	if _, err := remoteReadPruneNotice(root); !os.IsNotExist(err) {
		// A malformed/unsafe diagnostic must not silently suppress recovery.
		spacing = 15 * time.Minute
	}
	return now.Sub(info.ModTime()) < spacing, nil
}

// Callers hold .ws-prune.lock throughout publication/clear.
func remotePublishPruneNotice(root string, notice remotePruneNotice) error {
	if err := remotePruneSafeRoot(root); err != nil {
		return err
	}
	if len(notice.Failure) > remotePruneNoticeLimit {
		notice.Failure = strings.ToValidUTF8(notice.Failure[:remotePruneNoticeLimit], "")
	}
	raw, err := json.Marshal(notice)
	if err != nil {
		return err
	}
	// Truncate the value, never the encoded JSON. Escapes can require six
	// bytes per character, so measure the actual encoding at each step.
	for len(raw) > remotePruneNoticeLimit && len(notice.Failure) > 0 {
		notice.Failure = strings.ToValidUTF8(notice.Failure[:len(notice.Failure)/2], "")
		raw, err = json.Marshal(notice)
		if err != nil {
			return err
		}
	}
	if len(raw) > remotePruneNoticeLimit {
		return fmt.Errorf("prune notice metadata exceeds limit")
	}
	f, err := os.CreateTemp(root, ".ws-prune-notice-*")
	if err != nil {
		return err
	}
	path := f.Name()
	defer os.Remove(path)
	_, writeErr := f.Write(raw)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(path, filepath.Join(root, ".ws-prune-notice"))
}

func remoteClearPruneNotice(root string) error {
	if err := remotePruneSafeRoot(root); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(root, ".ws-prune-notice"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// A detached call can fail before it enters the sweep lock. Remember both
// sidecars and the root identity; the fallback may publish only while all are
// unchanged. Successful sweeps advance the timestamp, and failed sweeps replace
// the notice, so either outcome supersedes an earlier pre-sweep failure.
type remotePruneResultState [3]struct {
	info os.FileInfo
	id   remotePruneFileID
}

func remotePruneResultSnapshot(root string) (state remotePruneResultState, err error) {
	if err := remotePruneSafeRoot(root); err != nil {
		return state, err
	}
	for i, path := range []string{root, filepath.Join(root, ".ws-prune-last"), filepath.Join(root, ".ws-prune-notice")} {
		info, id, err := remotePruneLstatIdentity(path)
		if i > 0 && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return state, err
		}
		state[i].info, state[i].id = info, id
	}
	return state, nil
}

func remotePublishPruneFailure(root string, before remotePruneResultState, failure error) error {
	if err := remotePruneSafeRoot(root); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !remotePruneSameIdentity(root, info, before[0].id) {
		return nil
	}
	lock := flock.New(filepath.Join(root, ".ws-prune.lock"))
	defer lock.Close()
	if ok, err := lock.TryLock(); err != nil || !ok {
		return err
	}
	after, err := remotePruneResultSnapshot(root)
	if err != nil {
		return err
	}
	for i, old := range before {
		fresh := after[i]
		if (old.info == nil) != (fresh.info == nil) || old.id != fresh.id {
			return nil
		}
		// Creating the lock may change the root's mtime, but its identity must
		// remain pinned. Sidecar mtimes also detect in-place legacy updates.
		if i > 0 && old.info != nil && (!old.info.ModTime().Equal(fresh.info.ModTime()) || old.info.Size() != fresh.info.Size()) {
			return nil
		}
	}
	return remotePublishPruneNotice(root, remotePruneNotice{
		Timestamp: time.Now(), SweepID: uuid.NewString(), Failure: failure.Error(),
	})
}
