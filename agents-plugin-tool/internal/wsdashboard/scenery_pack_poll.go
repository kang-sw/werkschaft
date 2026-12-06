package wsdashboard

import (
	"errors"
	"io"
	"io/fs"
	"sort"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

// Observation metadata comes from the same pinned handles as validation.
// The read timestamp precedes reading bytes, so an overlapping edit cannot
// make a racily-clean stat reusable on the next tick.
type sceneryObservedFile struct {
	companionPackFile
	name     string
	observed map[string]companionStudioFile
	now      func() time.Time
}

func (f *sceneryObservedFile) Stat() (fs.FileInfo, error) {
	info, err := f.companionPackFile.Stat()
	if err == nil {
		f.observed[f.name] = companionStudioFile{size: info.Size(), modified: info.ModTime(), read: f.now()}
	}
	return info, err
}

func (s *SceneryPackStore) nowDev() time.Time {
	if s.devNow != nil {
		return s.devNow()
	}
	return time.Now()
}

// pollDev holds scanMu across observation and publication. The event hook only
// takes the hub lock, and never re-enters the store from publication.
func (s *SceneryPackStore) pollDev(opts wsconfig.Options, stopped <-chan struct{}) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	select {
	case <-stopped:
		return
	default:
	}
	old := s.active.Load()
	if old == nil || len(old.dev) == 0 {
		return
	}
	dev := append([]sceneryPackResult(nil), old.dev...)
	changed := false
	for i, result := range dev {
		select {
		case <-stopped:
			return
		default:
		}
		if s.devReusable(result) {
			continue
		}
		next := s.scanDev(result.folder)
		if next.pack == nil {
			next.pack = result.pack
		}
		dev[i] = next
		changed = true
	}
	if changed {
		s.publish(old.official, old.installed, dev)
	}
}

func (s *SceneryPackStore) devReusable(result sceneryPackResult) bool {
	dir, err := s.countedOpen()(nil, result.folder, true)
	if err != nil {
		return false
	}
	defer dir.Close()
	if !companionDirectory(dir) {
		return false
	}
	entries, err := dir.ReadDir(sceneryPackMaxFiles + 1)
	if err != nil && !errors.Is(err, io.EOF) || len(entries) > sceneryPackMaxFiles {
		return false
	}
	reusable := len(entries) == len(result.observed)
	for _, entry := range entries {
		if sceneryEntryCode(entry, false) != "" {
			reusable = false
			continue
		}
		s.count("stat")
		info, err := entry.Info()
		previous, ok := result.observed[entry.Name()]
		if err != nil || !ok || !previous.reusable(info) {
			reusable = false
		}
	}
	return reusable
}

func sceneryChangedFiles(previous, current *sceneryPack) []string {
	names := map[string]bool{}
	if previous != nil {
		for name := range previous.files {
			names[name] = true
		}
	}
	if current != nil {
		for name := range current.files {
			names[name] = true
		}
	}
	changed := []string{}
	for name := range names {
		var before, after []byte
		if previous != nil {
			before = previous.files[name]
		}
		if current != nil {
			after = current.files[name]
		}
		// Presence matters for empty files as well as their bytes.
		_, beforeOK := sceneryFileBytes(previous, name)
		_, afterOK := sceneryFileBytes(current, name)
		if beforeOK != afterOK || string(before) != string(after) {
			changed = append(changed, name)
		}
	}
	sort.Strings(changed)
	return changed
}
func sceneryFileBytes(pack *sceneryPack, name string) ([]byte, bool) {
	if pack == nil {
		return nil, false
	}
	data, ok := pack.files[name]
	return data, ok
}
