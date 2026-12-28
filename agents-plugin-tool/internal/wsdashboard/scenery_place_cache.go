package wsdashboard

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"sync"

	"github.com/kang-sw/devenv/internal/wscred"
)

const placeDiskDir = "scenery-place"

var (
	errPlaceDiskFull = errors.New("the place cache has no room left")
	errPlaceDiskBusy = errors.New("too many places are being saved")
	errPlaceGate     = errors.New("the place was not confirmed")
)

// The version is part of every name, so files of another version are neither
// read nor counted nor removed. Only a saved place has a first group.
var placeFileForm = regexp.MustCompile(fmt.Sprintf(
	`^(?:([0-9a-f]{32})\.v%[1]d\.place|[0-9a-f]{32}(?:\.v%[1]d\.part|-[0-9]{1,4}\.v%[1]d\.tile))$`, placeTable.Version))

func placeFileName(stem, kind string) string {
	return fmt.Sprintf("%s.v%d.%s", stem, placeTable.Version, kind)
}

// placeSaved is a file of the cache. A damaged one has only an ID and a size:
// it is not listed and goes first, but it counts until then.
type placeSaved struct {
	entry placeEntry
	size  int64
	same  [sha256.Size]byte // see placeSameness
}

// placeDisk keeps confirmed places, and the tiles that running searches moved
// out of memory, in one private directory. Every file is opened relative to
// the pinned directory without following links.
//
// Lock order: a lock of the caller, then slots, then mu. A slot is held only
// for the I/O of one call, and mu never while waiting for a slot. Neither is
// held while read or gate runs, so both may use the cache and take the
// caller's lock.
type placeDisk struct {
	limits placeLimits
	dir    *os.File
	slots  chan struct{} // bounds parallel tile I/O and place checks

	mu      sync.Mutex
	used    int64                  // bytes of all files, reserved before writing
	saved   []placeSaved           // oldest completion first
	pending []string               // IDs being published; their old files stay
	stages  map[string]*placeStage // by search
}

// openPlaceDisk opens the cache below the private directory of the daemon. It
// removes unfinished files and reads only the headers of the saved places.
func openPlaceDisk(dir string, limits placeLimits) (*placeDisk, error) {
	path := filepath.Join(dir, placeDiskDir)
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	pinned, err := openCompanionDirAt(nil, path)
	if err != nil {
		return nil, err
	}
	d := &placeDisk{limits: limits, dir: pinned, slots: make(chan struct{}, max(1, limits.Parallel)), stages: map[string]*placeStage{}}
	if err = wscred.RestrictPrivateDir(path); err == nil {
		err = d.restore()
	}
	if err != nil {
		pinned.Close()
		return nil, err
	}
	return d, nil
}

// close ends the use of the directory. The caller joins all other calls first.
func (d *placeDisk) close() error { return d.dir.Close() }

func (d *placeDisk) restore() error {
	files, err := d.dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, file := range files {
		name := file.Name()
		form := placeFileForm.FindStringSubmatch(name)
		if form == nil || form[1] == "" && d.remove(name) == nil {
			continue
		}
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		d.used += info.Size()
		if form[1] == "" {
			continue // not removable now, so it counts until the next start
		}
		saved := placeSaved{entry: placeEntry{ID: form[1]}, size: info.Size()}
		if opened, header, _, err := d.openPlace(form[1]); err == nil {
			opened.Close()
			saved.entry, saved.same = *header.Entry, placeSameness(header)
		}
		d.insert(saved)
	}
	d.trim(d.limits.DiskEntries)
	// Should this fail, later writes are refused for the same reason.
	_ = d.reserve(0)
	return nil
}

// placeID names the saved place of an eye. Eyes that agree to six decimals of
// a degree share it, also across the date line.
func placeID(eye placePoint) string {
	lat, lon := placeMicrodegrees(eye.Lat), placeMicrodegrees(eye.Lon)
	const half = 180_000_000
	lon = ((lon+half)%(2*half)+2*half)%(2*half) - half
	sum := sha256.Sum256(fmt.Appendf(nil, "%d,%d", lat, lon))
	return hex.EncodeToString(sum[:16])
}

// catalog lists the saved places from memory, newest first.
func (d *placeDisk) catalog() []placeEntry {
	d.mu.Lock()
	defer d.mu.Unlock()
	entries := make([]placeEntry, 0, len(d.saved))
	for _, saved := range slices.Backward(d.saved) {
		if saved.entry.Completed != "" {
			entries = append(entries, saved.entry)
		}
	}
	return entries
}

type placeFrame struct {
	*io.SectionReader
	io.Closer
}

// open returns the frame of a saved place and its length after checking every
// byte. An unknown ID gives fs.ErrNotExist and a damaged file errPlaceDamaged.
// It changes nothing on disk.
func (d *placeDisk) open(id string) (io.ReadSeekCloser, int64, error) {
	d.mu.Lock()
	known := d.find(id) >= 0
	d.mu.Unlock()
	if !known {
		return nil, 0, fs.ErrNotExist
	}
	d.slots <- struct{}{}
	defer func() { <-d.slots }()
	file, header, start, err := d.openPlace(id)
	if err != nil {
		return nil, 0, err
	}
	end, err := checkPlaceBodies(file, header.Records, start)
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return placeFrame{io.NewSectionReader(file, 0, end), file}, end, nil
}

// publish saves a complete place, replacing an older one of the same eye. It
// asks read for one body at a time, in record order, and skips records without
// bytes. Then it calls gate once, which calls commit under the caller's lock if
// the place is still wanted. Nothing is visible, and the older place stays,
// unless commit returns nil. A place that is saved already is confirmed
// without a write and keeps its completion time.
func (d *placeDisk) publish(ctx context.Context, header placeHeader, read func(i int) ([]byte, error), gate func(commit func() error) error) error {
	if err := checkPlaceHeader(header); err != nil {
		return err
	}
	frame, err := encodePlaceHeader(header)
	if err != nil {
		return err
	}
	id := header.Entry.ID
	saved := placeSaved{*header.Entry, placeFileSize(len(frame), header.Records), placeSameness(header)}
	if d.holds(saved) {
		if file, _, err := d.open(id); err == nil {
			file.Close()
			return d.confirm(ctx, gate, func() error {
				if i := d.find(id); i < 0 || d.saved[i].same != saved.same {
					return errPlaceGate
				}
				return nil
			})
		}
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	part := placeFileName(hex.EncodeToString(random[:]), "part")
	if err := d.begin(id, saved.size); err != nil {
		return err
	}
	kept := false
	defer func() { d.end(id, part, saved.size, kept) }()
	file, err := createCompanionTempAt(d.dir, part, 0o600)
	if err != nil {
		return err
	}
	defer file.Close() // before end, which may remove the file
	if err := writePlaceFile(ctx, file, frame, header.Records, read); err != nil {
		return err
	}
	return d.confirm(ctx, gate, func() error {
		err := d.replace(file, part, saved)
		kept = err == nil
		return err
	})
}

func (d *placeDisk) begin(id string, size int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.pending) >= cap(d.slots) {
		return errPlaceDiskBusy
	}
	d.pending = append(d.pending, id)
	err := d.reserve(size)
	if err != nil {
		d.pending = d.pending[:len(d.pending)-1]
	}
	return err
}

func (d *placeDisk) end(id, part string, size int64, kept bool) {
	gone := !kept && d.remove(part) == nil
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.Index(d.pending, id)
	d.pending = slices.Delete(d.pending, i, i+1)
	if gone {
		d.used -= size
	}
}

// confirm runs act under mu, at most once, and only while gate runs.
func (d *placeDisk) confirm(ctx context.Context, gate func(commit func() error) error, act func() error) error {
	ended, result := false, errPlaceGate
	defer func() {
		d.mu.Lock()
		ended = true
		d.mu.Unlock()
	}()
	err := gate(func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if ended || result == nil {
			return errPlaceGate
		}
		if result = ctx.Err(); result == nil {
			result = act()
		}
		return result
	})
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return result
}

func (d *placeDisk) holds(saved placeSaved) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.find(saved.entry.ID)
	return i >= 0 && d.saved[i].same == saved.same
}

// remove deletes a file. A file that is already gone is a success.
func (d *placeDisk) remove(name string) error {
	if err := removeCompanionAt(d.dir, name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// The methods below need mu.

func (d *placeDisk) find(id string) int {
	return slices.IndexFunc(d.saved, func(saved placeSaved) bool { return saved.entry.ID == id })
}

func (d *placeDisk) insert(saved placeSaved) {
	i := sort.Search(len(d.saved), func(i int) bool { return d.saved[i].entry.Completed > saved.entry.Completed })
	d.saved = slices.Insert(d.saved, i, saved)
}

// reserve counts bytes that are about to be written, and removes the oldest
// places if there is no room. It removes none if that would not be enough.
func (d *placeDisk) reserve(size int64) error {
	limit := int64(d.limits.DiskBytes) - size
	left := d.used
	for i := 0; i < len(d.saved) && left > limit; i++ {
		if !slices.Contains(d.pending, d.saved[i].entry.ID) {
			left -= d.saved[i].size
		}
	}
	if left > limit {
		return errPlaceDiskFull
	}
	for i := 0; i < len(d.saved) && d.used > limit; {
		if !d.evict(i) {
			i++
		}
	}
	if d.used > limit {
		return errPlaceDiskFull
	}
	d.used += size
	return nil
}

// trim removes the oldest places until at most count are left.
func (d *placeDisk) trim(count int) bool {
	for i := 0; i < len(d.saved) && len(d.saved) > count; {
		if !d.evict(i) {
			i++
		}
	}
	return len(d.saved) <= count
}

// evict removes a saved place, unless a new file for it is on its way.
func (d *placeDisk) evict(i int) bool {
	id := d.saved[i].entry.ID
	if slices.Contains(d.pending, id) || d.remove(placeFileName(id, "place")) != nil {
		return false
	}
	d.used -= d.saved[i].size
	d.saved = slices.Delete(d.saved, i, i+1)
	return true
}

func (d *placeDisk) replace(file *os.File, part string, saved placeSaved) error {
	id := saved.entry.ID
	if d.find(id) < 0 && !d.trim(d.limits.DiskEntries-1) {
		return errPlaceDiskFull
	}
	if err := renameCompanionAt(d.dir, file, part, placeFileName(id, "place")); err != nil {
		return err
	}
	if i := d.find(id); i >= 0 {
		d.used -= d.saved[i].size
		d.saved = slices.Delete(d.saved, i, i+1)
	}
	d.insert(saved)
	return nil
}
