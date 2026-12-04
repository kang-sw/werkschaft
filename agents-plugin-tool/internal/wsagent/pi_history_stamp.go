package wsagent

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func (r *Runner) retiredPiArchiveStamps() map[string]wsmeta.RetiredPiArchiveStamp {
	if r.piArchiveStamps == nil {
		r.piArchiveStamps = make(map[string]wsmeta.RetiredPiArchiveStamp)
		if r.metaSnap != nil {
			for id, stamp := range r.metaSnap.RetiredPiArchives {
				r.piArchiveStamps[id] = stamp
			}
		} else if r.meta != nil {
			stamps, err := r.meta.RetiredPiArchives(context.Background())
			if err != nil {
				fmt.Fprintf(r.opts.Log, "agent: read retired Pi archive stamps: %v\n", err)
			} else {
				r.piArchiveStamps = stamps
			}
		}
	}
	return r.piArchiveStamps
}

var retiredPiSegmentName = regexp.MustCompile(`^seg-[0-9]{16}[.]jsonl$`)

func retiredPiSourceFingerprint(source string) (wsmeta.RetiredPiArchiveStamp, error) {
	var stamp wsmeta.RetiredPiArchiveStamp
	for _, file := range []struct {
		name        string
		present     *bool
		size, mtime *int64
	}{
		{"registration.json", &stamp.RegistrationPresent, &stamp.RegistrationSize, &stamp.RegistrationMtime},
		{wslive.SnapshotName, &stamp.SnapshotPresent, &stamp.SnapshotSize, &stamp.SnapshotMtime},
		{retiredPiSessionFile, &stamp.PiPresent, &stamp.PiSize, &stamp.PiMtime},
	} {
		info, err := wsstate.Lstat(filepath.Join(source, file.name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return stamp, err
		}
		if !info.Mode().IsRegular() {
			return stamp, fmt.Errorf("retired Pi history file %s is not regular", file.name)
		}
		*file.present, *file.size, *file.mtime = true, info.Size(), info.ModTime().UnixNano()
		if file.name == retiredPiSessionFile {
			stamp.PiIdentity, err = retiredPiFileIdentity(filepath.Join(source, file.name), info)
			if err != nil {
				return stamp, err
			}
		}
	}
	entries, err := wsstate.ReadDir(wslive.RingDir(source))
	if errors.Is(err, os.ErrNotExist) {
		return stamp, nil
	}
	if err != nil {
		return stamp, err
	}
	hasSegments, hasLegacy := false, false
	var legacyNames []string
	var latestName string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		switch {
		case retiredPiSegmentName.MatchString(name):
			hasSegments = true
		case !strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".json"):
			hasLegacy = true
			legacyNames = append(legacyNames, name)
		default:
			continue
		}
		stamp.RingSegmentCount++
		if name > latestName {
			latestName = name
		}
	}
	// A rollback writer can replace one legacy entry while retaining the same
	// count. With segments also present their names sort after legacy entries,
	// so one newest-file stamp cannot cover both independently writable formats.
	if hasSegments && hasLegacy {
		return stamp, errors.New("mixed retired Pi ring requires full verification")
	}
	if latestName != "" {
		info, err := wsstate.Lstat(filepath.Join(wslive.RingDir(source), latestName))
		if err != nil {
			return stamp, err
		}
		if !info.Mode().IsRegular() {
			return stamp, errors.New("retired Pi ring segment is not regular")
		}
		stamp.RingLatestSize, stamp.RingLatestMtime = info.Size(), info.ModTime().UnixNano()
		if hasLegacy {
			// Legacy-only rings can insert a delayed entry sorting before the
			// newest name while evicting the oldest entry at RingHistoryCap,
			// leaving count and latest file stats identical. Fold the sorted
			// legacy entry membership into RingLatestName so any membership
			// change invalidates the cached stamp without altering the schema.
			slices.Sort(legacyNames)
			h := sha256.New()
			for _, name := range legacyNames {
				h.Write([]byte(name))
				h.Write([]byte{0})
			}
			stamp.RingLatestName = fmt.Sprintf("%s#legacy:%x", latestName, h.Sum(nil))
		} else {
			stamp.RingLatestName = latestName
		}
	}
	return stamp, nil
}

func retiredPiFingerprintMatches(a, b wsmeta.RetiredPiArchiveStamp) bool {
	a.ReplyID, b.ReplyID = "", ""
	a.RecordSHA256, b.RecordSHA256 = "", ""
	a.VerifiedAt, b.VerifiedAt = 0, 0
	a.PiHardlinked, b.PiHardlinked = false, false
	return a == b
}

func retiredPiStampClean(stamp wsmeta.RetiredPiArchiveStamp) bool {
	for _, file := range []struct {
		present bool
		mtime   int64
	}{
		{stamp.RegistrationPresent, stamp.RegistrationMtime},
		{stamp.SnapshotPresent, stamp.SnapshotMtime},
		{stamp.PiPresent, stamp.PiMtime},
		{stamp.RingLatestName != "", stamp.RingLatestMtime},
	} {
		if file.present && (file.mtime > stamp.VerifiedAt || stamp.VerifiedAt-file.mtime < int64(2*time.Second)) {
			return false
		}
	}
	return true
}

func (r *Runner) rememberRetiredPiArchive(id, source, archive string, recBytes []byte, before wsmeta.RetiredPiArchiveStamp) {
	stamps := r.retiredPiArchiveStamps()
	delete(stamps, id)
	stamp, err := retiredPiSourceFingerprint(source)
	if err != nil || !retiredPiFingerprintMatches(before, stamp) {
		return
	}
	stamp.ReplyID = id
	stamp.RecordSHA256 = fmt.Sprintf("%x", sha256.Sum256(recBytes))
	stamp.VerifiedAt = r.opts.Now().UnixNano()
	if stamp.PiPresent {
		live, liveErr := wsstate.Lstat(filepath.Join(source, retiredPiSessionFile))
		saved, savedErr := wsstate.Lstat(filepath.Join(archive, retiredPiSessionFile))
		if liveErr != nil || savedErr != nil {
			return
		}
		stamp.PiHardlinked = os.SameFile(live, saved)
	}
	if err := r.meta.PutRetiredPiArchive(context.Background(), stamp); err != nil {
		fmt.Fprintf(r.opts.Log, "agent %s: save retired Pi archive stamp: %v\n", id, err)
		return
	}
	stamps[id] = stamp
}
