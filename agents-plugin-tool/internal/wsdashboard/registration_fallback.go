package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (d *Daemon) registrationFallback(id string, insights bool) (Registration, error) {
	if !ValidReplyID(id) {
		return ReadRegistration("", id)
	}
	if d == nil {
		return Registration{}, os.ErrNotExist
	}
	a := d.archive
	if a.evicting(id) {
		return ReadRegistration(d.dir, id)
	}

	key := registrationFallbackKey{dir: filepath.Clean(d.dir), id: id}
	entry, epoch, cached := registrationFallbacks.get(key, a)
	if !cached && a.Enabled() {
		a.registrationCatalogReads.Add(1)
		rows, err := a.meta.CatalogGet(context.Background(), []string{id})
		if err != nil {
			return ReadRegistration(d.dir, id)
		}
		if row, ok := rows[id]; ok {
			entry.location = row.Location
			if row.Location == wsmeta.ArchiveArchived || row.Location == wsmeta.ArchiveConflict {
				marked, err := a.meta.ExpiryMarked(context.Background(), []string{id})
				if err != nil {
					return ReadRegistration(d.dir, id)
				}
				if len(marked) > 0 {
					return Registration{}, os.ErrNotExist
				}
				entry.rowJSON = bytes.Clone(row.RowJSON)
			}
		}
	}

	sessionsRoot := filepath.Join(d.dir, sessionsDirName)
	var rootInfo os.FileInfo
	var rootErr error
	var rootChecked bool
	var staleNegative bool
	if cached && entry.negative.Identity != "" && entry.location != wsmeta.ArchiveConflict {
		rootInfo, rootErr = wsstate.Stat(sessionsRoot)
		rootChecked = true
		if rootErr == nil && wsstate.MatchDirStamp(entry.negative, rootInfo) && time.Since(rootInfo.ModTime()) >= fileCacheRacyWindow {
			if entry.location == wsmeta.ArchiveArchived {
				return archivedRegistrationResult(id, entry.rowJSON, insights)
			}
			return Registration{}, os.ErrNotExist
		}
		if rootErr != nil && !errors.Is(rootErr, os.ErrNotExist) {
			return Registration{}, rootErr
		}
		entry.negative = wsstate.DirStamp{}
		staleNegative = true
	}

	storeEntry := func() {
		if !a.evicting(id) && (!cached || staleNegative || entry.negative.Identity != "") {
			registrationFallbacks.store(key, a, epoch, entry)
		}
	}

	switch entry.location {
	case wsmeta.ArchiveArchived:
		if !rootChecked {
			rootInfo, rootErr = wsstate.Stat(sessionsRoot)
		}
		if rootErr != nil {
			storeEntry()
			if !errors.Is(rootErr, os.ErrNotExist) {
				return Registration{}, rootErr
			}
			return archivedRegistrationResult(id, entry.rowJSON, insights)
		}
		// Verify a stable aged root stamp before testing the missing session
		// directory so an external mkdir during the probe invalidates the stamp.
		rootStamp := stableAgedRootStamp(rootInfo)
		_, dirErr := wsstate.Stat(SessionDir(d.dir, id))
		if dirErr != nil {
			if !errors.Is(dirErr, os.ErrNotExist) {
				storeEntry()
				return Registration{}, dirErr
			}
			if rootStamp.Identity != "" && !a.evicting(id) {
				entry.negative = rootStamp
			}
			storeEntry()
			return archivedRegistrationResult(id, entry.rowJSON, insights)
		}
		reg, err := readHotRegistrationWithInsights(d.dir, id, entry.rowJSON, insights)
		storeEntry()
		return reg, err

	case wsmeta.ArchiveConflict:
		entry.negative = wsstate.DirStamp{}
		reg, err := readHotRegistrationWithInsights(d.dir, id, entry.rowJSON, insights)
		storeEntry()
		return reg, err

	default:
		reg, err := ReadRegistration(d.dir, id)
		if err == nil {
			storeEntry()
			return reg, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			storeEntry()
			return Registration{}, err
		}
		if !rootChecked {
			rootInfo, rootErr = wsstate.Stat(sessionsRoot)
		}
		if rootErr != nil {
			storeEntry()
			if !errors.Is(rootErr, os.ErrNotExist) {
				return Registration{}, rootErr
			}
			return Registration{}, err
		}
		if rootStamp := stableAgedRootStamp(rootInfo); rootStamp.Identity != "" {
			_, dirErr := wsstate.Stat(SessionDir(d.dir, id))
			if dirErr != nil {
				if !errors.Is(dirErr, os.ErrNotExist) {
					storeEntry()
					return Registration{}, dirErr
				}
				if !a.evicting(id) {
					entry.negative = rootStamp
				}
			}
		}
		storeEntry()
		return Registration{}, err
	}
}

func stableAgedRootStamp(info os.FileInfo) wsstate.DirStamp {
	if info == nil || !info.IsDir() || time.Since(info.ModTime()) < fileCacheRacyWindow {
		return wsstate.DirStamp{}
	}
	return wsstate.DirStampOf(info)
}

func archivedRegistrationResult(id string, rowJSON []byte, insights bool) (Registration, error) {
	if !insights {
		return Registration{}, os.ErrNotExist
	}
	if reg, ok := decodeArchiveRowRegistration(id, rowJSON); ok {
		return reg, nil
	}
	return Registration{}, os.ErrNotExist
}

func readHotRegistrationWithInsights(dir, id string, rowJSON []byte, insights bool) (Registration, error) {
	reg, err := ReadRegistration(dir, id)
	if err == nil {
		return reg, nil
	}
	if insights {
		if rowReg, ok := decodeArchiveRowRegistration(id, rowJSON); ok {
			return rowReg, nil
		}
	}
	return Registration{}, err
}

func decodeArchiveRowRegistration(id string, rowJSON []byte) (Registration, bool) {
	trimmed := bytes.TrimSpace(rowJSON)
	if len(trimmed) == 0 {
		return Registration{}, false
	}
	var session Session
	if err := json.Unmarshal(trimmed, &session); err != nil {
		return Registration{}, false
	}
	if session.Registration.ReplyID != id {
		return Registration{}, false
	}
	return session.Registration.clone(), true
}
