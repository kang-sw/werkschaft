package wsgit

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// LockHolderMeta is best-effort diagnostic data, never proof of ownership.
type LockHolderMeta struct {
	Token      string `json:"token"`
	PID        int    `json:"pid"`
	Operation  string `json:"operation"`
	AcquiredAt string `json:"acquired_at"`
	SessionKey string `json:"session_key,omitempty"`
	Worktree   string `json:"worktree,omitempty"`
	Branch     string `json:"branch,omitempty"`
}

var lockMetaCreateTemp = wsstate.CreateTemp
var lockMetaRename = os.Rename
var lockMetaRemove = os.Remove

// LockMetaPath keeps diagnostics outside the mandatory byte-range lock.
func LockMetaPath(lockPath string) string { return lockPath + ".meta" }

// WriteLockHolderMeta publishes diagnostics with one replacement attempt. In
// particular, Windows sharing violations must not invoke a retry loop here.
func WriteLockHolderMeta(lockPath string, meta LockHolderMeta) string {
	if meta.Token == "" {
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err == nil {
			meta.Token = hex.EncodeToString(buf[:])
		} else {
			meta.Token = fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())
		}
	}
	if meta.PID <= 0 {
		meta.PID = os.Getpid()
	}
	if meta.AcquiredAt == "" {
		meta.AcquiredAt = time.Now().UTC().Format(time.RFC3339)
	}
	payload, err := json.Marshal(meta)
	if err != nil {
		return meta.Token
	}
	tmp, err := lockMetaCreateTemp(filepath.Dir(lockPath), filepath.Base(lockPath)+".*.tmp")
	if err != nil {
		return meta.Token
	}
	name := tmp.Name()
	defer func() {
		if name != "" {
			_ = os.Remove(name)
		}
	}()
	_, writeErr := tmp.Write(payload)
	closeErr := tmp.Close()
	if writeErr != nil || closeErr != nil {
		return meta.Token
	}
	wsstate.CountFileIO("atomic_replace")
	if lockMetaRename(name, LockMetaPath(lockPath)) == nil {
		name = ""
	}
	return meta.Token
}

// ReadLockHolderMeta reads the last observed holder once, tolerating old writers.
func ReadLockHolderMeta(lockPath string) (*LockHolderMeta, bool) {
	data, err := wsstate.ReadFileOnce(LockMetaPath(lockPath))
	if err != nil {
		return nil, false
	}
	var meta LockHolderMeta
	if json.Unmarshal(data, &meta) != nil || (meta.PID <= 0 && meta.Operation == "" && meta.Token == "") {
		return nil, false
	}
	return &meta, true
}

// ClearLockHolderMeta removes only the generation published by this holder.
func ClearLockHolderMeta(lockPath, token string) {
	if token == "" {
		return
	}
	meta, ok := ReadLockHolderMeta(lockPath)
	if !ok || meta.Token != token {
		return
	}
	wsstate.CountFileIO("remove")
	_ = lockMetaRemove(LockMetaPath(lockPath))
}

// FormatLockHolderMeta labels stale or best-effort data explicitly.
func FormatLockHolderMeta(lockPath string) string {
	meta, ok := ReadLockHolderMeta(lockPath)
	if !ok {
		return ""
	}
	out := fmt.Sprintf("last_observed_holder={pid=%d operation=%q acquired_at=%q", meta.PID, meta.Operation, meta.AcquiredAt)
	out += fmt.Sprintf(" pid_status=%s (best-effort)", lockPIDStatus(meta.PID))
	if acquired, err := time.Parse(time.RFC3339Nano, meta.AcquiredAt); err == nil {
		held := time.Since(acquired)
		if held < 0 {
			held = 0
		}
		out += fmt.Sprintf(" held_for=%s", held.Round(time.Second))
	}
	if meta.SessionKey != "" {
		out += fmt.Sprintf(" session_key=%q", meta.SessionKey)
	}
	if meta.Worktree != "" {
		out += fmt.Sprintf(" worktree=%q", meta.Worktree)
	}
	if meta.Branch != "" {
		out += fmt.Sprintf(" branch=%q", meta.Branch)
	}
	return out + "}"
}
