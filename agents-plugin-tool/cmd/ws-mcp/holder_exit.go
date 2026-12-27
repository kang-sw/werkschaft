package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
)

// persistHolderExit records lead-holder exits without creating or taking over a row.
func persistHolderExit(dir string, logw io.Writer, listings ...func() wsholder.Listing) func(wsholder.Descriptor, wsholder.Exit) error {
	return func(desc wsholder.Descriptor, exit wsholder.Exit) error {
		var session struct {
			Kind    string `json:"kind"`
			ReplyID string `json:"reply_id"`
		}
		if json.Unmarshal(desc.Session, &session) != nil || session.Kind != "lead" || !wsdashboard.ValidReplyID(session.ReplyID) {
			return nil
		}
		if _, err := os.Stat(wsdashboard.SessionDir(dir, session.ReplyID)); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
		unlock, err := wsdashboard.LockRegistration(dir, session.ReplyID)
		if err != nil {
			return err
		}
		defer unlock()
		row, err := wsdashboard.ReadRegistration(dir, session.ReplyID)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !row.Hosted {
			return nil
		}
		// Cleanup can report an exit after cutover repaired this row. Only
		// a known earlier start proves the exit belongs to the old holder:
		// a restarted lead can inherit the same idle stop.
		oldTime, oldErr := time.Parse(time.RFC3339Nano, row.HostStoppedAt)
		if row.HostStopped && row.HostExitReason == "idle_timeout" && oldErr == nil && desc.StartedAt > 0 {
			// Match holderhub.persistExit rounding for equal fractional timestamps.
			stopSeconds := float64(oldTime.UnixNano()) / float64(time.Second)
			if desc.StartedAt < stopSeconds {
				if logw != nil {
					fmt.Fprintf(logw, "holder exit skipped: reply_id=%s holder_id=%q reason=started_before_idle_stop\n", session.ReplyID, desc.ID)
				}
				return nil
			}
		}
		// A restarted lead has a newer holder even before that holder has
		// exited. Do not attach an old holder's outcome to that process.
		var others []wsholder.Info
		if len(listings) > 0 {
			others = listings[0]().Holders
		} else {
			entries, err := os.ReadDir(filepath.Join(dir, wsholder.DirName))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			for _, entry := range entries {
				if !entry.IsDir() || entry.Name() == desc.ID || !wsholder.ValidID(entry.Name()) {
					continue
				}
				other, err := wsholder.ReadDescriptor(filepath.Join(dir, wsholder.DirName, entry.Name()))
				if err != nil {
					continue
				}
				others = append(others, wsholder.Info{ID: other.ID, Session: other.Session, StartedAt: int64(other.StartedAt * 1000)})
			}
		}
		for _, other := range others {
			if other.ID == desc.ID || other.StartedAt <= int64(desc.StartedAt*1000) {
				continue
			}
			var otherSession struct {
				Kind    string `json:"kind"`
				ReplyID string `json:"reply_id"`
			}
			if json.Unmarshal(other.Session, &otherSession) == nil && otherSession.Kind == "lead" && otherSession.ReplyID == session.ReplyID {
				return nil
			}
		}
		// An older holder must not replace a newer recorded exit.
		newTime, newErr := time.Parse(time.RFC3339Nano, exit.StoppedAt)
		if oldErr == nil && (newErr != nil || oldTime.After(newTime)) {
			return nil
		}
		row.HostExitCode, row.HostExitSignal, row.HostExitReason, row.HostStoppedAt = exit.ExitCode, exit.Signal, exit.Reason, exit.StoppedAt
		return wsdashboard.WriteRegistration(dir, row)
	}
}
