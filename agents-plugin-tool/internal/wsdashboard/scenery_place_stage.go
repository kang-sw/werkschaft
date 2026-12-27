package wsdashboard

import (
	"errors"
	"fmt"
	"io"
	"regexp"
)

var errPlaceStage = errors.New("the search has no such stored tile")

var placeSearchForm = regexp.MustCompile(`^[0-9a-f]{32}$`)

type placeSpill struct {
	size  int64
	ready bool // written completely; its writer owns it until then
}

// placeStage holds the tiles of one search. Once closed it only shrinks.
type placeStage struct {
	files  map[int]placeSpill
	closed bool
}

func placeStageName(search string, n int) string {
	return placeFileName(fmt.Sprintf("%s-%d", search, n), "tile")
}

// stage stores tile n of a search on disk. It never replaces a stored tile. A
// call that begins after discard has ended starts the search anew, so the
// caller joins its writers before discard, or discards again after them.
func (d *placeDisk) stage(search string, n int, data []byte) error {
	if !placeSearchForm.MatchString(search) || n < 0 || n >= d.limits.Requests {
		return errPlaceStage
	}
	if len(data) > d.limits.TileBytes {
		return errPlaceFetchTooLarge
	}
	d.slots <- struct{}{}
	defer func() { <-d.slots }()
	stage, err := d.beginStage(search, n, int64(len(data)))
	if err != nil {
		return err
	}
	file, err := createCompanionTempAt(d.dir, placeStageName(search, n), 0o600)
	if err == nil {
		_, err = file.Write(data)
		err = errors.Join(err, file.Close())
	}
	return d.endStage(search, stage, n, err)
}

func (d *placeDisk) beginStage(search string, n int, size int64) (*placeStage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	stage := d.stages[search]
	if stage == nil {
		stage = &placeStage{files: map[int]placeSpill{}}
	}
	if _, taken := stage.files[n]; taken || stage.closed {
		return nil, errPlaceStage
	}
	if err := d.reserve(size); err != nil {
		return nil, err
	}
	stage.files[n] = placeSpill{size: size}
	d.stages[search] = stage
	return stage, nil
}

// endStage makes a written tile readable. It removes the tile if writing failed
// or the search has ended meanwhile.
func (d *placeDisk) endStage(search string, stage *placeStage, n int, err error) error {
	d.mu.Lock()
	if err == nil && stage.closed {
		err = errPlaceStage
	}
	stage.files[n] = placeSpill{size: stage.files[n].size, ready: err == nil}
	d.mu.Unlock()
	if err != nil {
		err = errors.Join(err, d.unstage(search, stage, n))
	}
	return err
}

// unstage removes a tile. If that fails, the tile still counts and a later
// discard tries again.
func (d *placeDisk) unstage(search string, stage *placeStage, n int) error {
	err := d.remove(placeStageName(search, n))
	d.mu.Lock()
	defer d.mu.Unlock()
	spill, held := stage.files[n]
	if !held {
		return nil // another discard was faster
	}
	if err != nil {
		stage.files[n] = placeSpill{size: spill.size, ready: true}
		return err
	}
	d.used -= spill.size
	delete(stage.files, n)
	if len(stage.files) == 0 {
		delete(d.stages, search)
	}
	return nil
}

// load returns a stored tile if it still matches its record.
func (d *placeDisk) load(search string, n int, record placeRecord) ([]byte, error) {
	d.mu.Lock()
	var spill placeSpill
	if stage := d.stages[search]; stage != nil && !stage.closed {
		spill = stage.files[n]
	}
	d.mu.Unlock()
	if !spill.ready {
		return nil, errPlaceStage
	}
	d.slots <- struct{}{}
	defer func() { <-d.slots }()
	file, size, err := d.openFile(placeStageName(search, n))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if size != spill.size || size != int64(record.Length) {
		return nil, errPlaceDamaged
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(file, data); err != nil {
		return nil, err
	}
	if !record.matches(data) {
		return nil, errPlaceDamaged
	}
	return data, nil
}

// discard removes all tiles of a search and refuses more from calls that are
// still running. After an error it can be called again.
func (d *placeDisk) discard(search string) error {
	d.mu.Lock()
	stage := d.stages[search]
	var ready []int
	if stage != nil {
		stage.closed = true
		for n, spill := range stage.files {
			if spill.ready {
				ready = append(ready, n)
			}
		}
	}
	d.mu.Unlock()
	var failed error
	for _, n := range ready {
		if err := d.unstage(search, stage, n); err != nil {
			failed = err
		}
	}
	return failed
}
