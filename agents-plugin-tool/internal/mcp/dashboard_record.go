package mcp

import (
	"bytes"
	"errors"
	"io"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// lookupRecord finds the session record behind reg: the top-level lead
// record rooted at reg.Project whose key maps to reg.ReplyID. It returns the
// key (which never leaves this process) and the decoded record with every
// part; raw is always nil, since only ReadSession's fingerprint hashes the
// record bytes and the board's JSON (lookupRecordWithActivity). readErr
// preserves transient failures separately from a genuinely absent or
// mismatched identity.
func (src *DashboardSessionSource) lookupRecord(reg wsdashboard.Registration) (key string, raw []byte, record sessionRecord, ok bool, readErr error) {
	return src.lookupRecordMode(reg, boardReadFull, true, false)
}

// Index polling reads the same snapshot without renewing a board's idle lease.
// withRaw collects the record files' bytes and marshals the board snapshot
// into raw; without it no board JSON is built (a page or history read would
// marshal the whole board only to drop it).
func (src *DashboardSessionSource) lookupRecordWithActivity(reg wsdashboard.Registration, activity, withRaw bool) (key string, raw []byte, record sessionRecord, ok bool, readErr error) {
	return src.lookupRecordMode(reg, boardReadFull, activity, withRaw)
}

func (src *DashboardSessionSource) lookupRecordMode(reg wsdashboard.Registration, mode boardReadMode, activity, withRaw bool) (key string, raw []byte, record sessionRecord, ok bool, readErr error) {
	d, err := src.store.dirs()
	if err != nil {
		return "", nil, sessionRecord{}, false, err
	}
	for attempt := 0; attempt < 2; attempt++ {
		keys, err := src.keysFor(d, reg.ReplyID, attempt > 0)
		if err != nil {
			readErr = err
			continue
		}
		for _, key := range keys {
			// Validate identity before reading board/content: an old page
			// must not survive a genuine mismatch behind a busy board lock.
			identity, identityErr := src.store.loadRecordWithBoard(d, key, partKey, nil, nil)
			if identityErr != nil {
				if errors.Is(identityErr, errSessionUnreadable) || !errors.Is(identityErr, errSessionNotFound) {
					readErr = identityErr
				}
				continue
			}
			if identity.Root != reg.Project || identity.Scope != string(roleLead) || identity.Parent != "" {
				return "", nil, sessionRecord{}, false, nil
			}
			var buf bytes.Buffer
			var sink io.Writer
			if withRaw {
				sink = &buf
			}
			record, err := src.store.loadRecordWithBoard(d, key, partAll, sink, func(rec *sessionRecord, key string, raw io.Writer, legacy legacyBoardReader) error {
				return src.store.readWhiteboardMode(rec, key, raw, legacy, activity, mode)
			})
			if err != nil {
				if errors.Is(err, errSessionUnreadable) || !errors.Is(err, errSessionNotFound) {
					readErr = err
				}
				continue
			}
			if record.Root != reg.Project || record.Scope != string(roleLead) || record.Parent != "" {
				return "", nil, sessionRecord{}, false, nil
			}
			if !withRaw {
				return key, nil, record, true, nil
			}
			return key, buf.Bytes(), record, true, nil
		}
	}
	return "", nil, sessionRecord{}, false, readErr
}

func (record sessionRecord) boardMetadata() *wswhiteboard.State {
	if record.boardDisplay != nil {
		return record.boardDisplay.Metadata()
	}
	return record.Whiteboard
}
