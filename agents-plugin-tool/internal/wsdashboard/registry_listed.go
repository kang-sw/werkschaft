package wsdashboard

import (
	"os"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// registrationListedRevalidate bounds how long a sweep trusts a session
// directory's listing stamp without one real stat of the registration file.
// Every in-tree writer replaces the file whole (rename into the directory),
// which moves the directory's mtime; only a foreign in-place edit would not,
// and this bound surfaces active edits within an hour and ended edits within
// 24 hours. Atomic replacements still invalidate immediately. Point reads
// (ReadRegistration: nudges, resume, delivery) always stat and are unaffected.
const registrationListedRevalidate = time.Hour
const registrationListedEndedRevalidate = 24 * time.Hour

var registrationListedNow = time.Now

// readRegistrationListed is ReadRegistration for a directory listing's entry.
// A sweep over hundreds of mostly ended or idle sessions otherwise stats every
// registration file every pass, though nothing changed. Here a row whose
// session-directory entry still carries the stamp it had when the row was last
// checked (mode, size, mtime, identity: wsstate.SameDirMetadata, free on
// Windows because the listing already holds it) is served from memory with no
// stat and no read. The stamp is only trusted once it is older than
// fileCacheRacyWindow at the time of the check, so a replacement landing in the
// same timestamp granule cannot hide behind it. The listing stamp is taken
// before the file is stat-ed, so a write in between leaves the row newer than
// its stamp and the next sweep re-checks it.
func readRegistrationListed(dir string, entry os.DirEntry) (Registration, error) {
	reg, _, _, _, err := readRegistrationListedDetail(dir, entry)
	return reg, err
}

func readRegistrationListedDetail(dir string, entry os.DirEntry) (Registration, wsstate.DirStamp, bool, bool, error) {
	id := entry.Name()
	path := filepath.Join(SessionDir(dir, id), registrationFileName)
	registrationCache.mu.Lock()
	cached, ok := registrationCache.entries[path]
	registrationCache.mu.Unlock()
	listed, infoErr := entry.Info()
	if infoErr != nil {
		listed = nil
	}
	now := registrationListedNow()
	revalidate := registrationListedRevalidate
	if cached.reg.EndedAt != "" {
		revalidate = registrationListedEndedRevalidate
	}
	stamp := wsstate.DirStampOf(listed)
	if listed == nil || time.Since(listed.ModTime()) < fileCacheRacyWindow {
		stamp = wsstate.DirStamp{}
	}
	knownStamp := cached.dirStamp.Identity != "" || cached.dirInfo != nil
	matches := stamp.Identity != "" && (wsstate.MatchDirStamp(cached.dirStamp, listed) || wsstate.SameDirMetadata(cached.dirInfo, listed))
	revalidated := ok && !cached.dirAt.IsZero() && now.Sub(cached.dirAt) >= revalidate
	changed := (ok && knownStamp && !matches) || revalidated
	if ok && matches && !revalidated {
		return cached.reg.clone(), stamp, false, false, nil
	}
	reg, err := ReadRegistration(dir, id)
	if err != nil {
		return reg, stamp, changed, revalidated, err
	}
	registrationCache.mu.Lock()
	if e, ok := registrationCache.entries[path]; ok {
		if stamp.Identity != "" {
			e.dirInfo, e.dirStamp, e.dirAt = listed, stamp, now
		} else if cached.dirAt.IsZero() || revalidated {
			e.dirAt = now
		} else {
			e.dirAt = cached.dirAt
		}
		registrationCache.entries[path] = e
	}
	registrationCache.mu.Unlock()
	return reg, stamp, changed, revalidated, nil
}
