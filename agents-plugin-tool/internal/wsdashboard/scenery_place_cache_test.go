package wsdashboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

const placeTestSearch = "0123456789abcdef0123456789abcdef"

// placeTestPlace is a place to save: its header, and one body per record.
type placeTestPlace struct {
	placeHeader
	bodies [][]byte
}

func placeTestTime(minute int) string {
	return time.Date(2026, 12, 27, 12, minute, 0, 0, time.UTC).Format(placeTimeLayout)
}

// newPlaceTestPlace has a height tile of the given size, an empty map tile and
// one that the service does not have.
func newPlaceTestPlace(eye placePoint, minute, size int) *placeTestPlace {
	view := placeView{Eye: eye, Altitude: 60, Bearing: 90, HalfAngle: 44, Near: 4000, Far: 30000, NearRound: 1300, FarRound: 6000}
	point := placePoint{Lat: 37.2, Lon: 128.5}
	place := &placeTestPlace{placeHeader: placeHeader{
		Version: placeTable.Version,
		Look:    &placeLook{Generation: int64(minute), Point: point},
		Entry:   &placeEntry{ID: placeID(eye), Point: point, View: view, Completed: placeTestTime(minute), Settlement: "present"},
		Credits: []string{placeTable.Map.Credit, placeTable.Height.Credit},
	}}
	add := func(tile placeTile, body []byte, mark func(*placeRecord)) {
		sum := sha256.Sum256(body)
		record := placeRecord{Tile: tile, Retrieved: placeTestTime(0), Length: len(body), SHA256: hex.EncodeToString(sum[:])}
		mark(&record)
		place.Records, place.bodies = append(place.Records, record), append(place.bodies, body)
	}
	add(placeTestHeight.Tile, bytes.Repeat([]byte{byte(minute) + 1}, size), func(*placeRecord) {})
	add(placeTestMap.Tile, placeTestEmpty, func(r *placeRecord) { r.Empty, r.Encoding, r.Date = true, "gzip", "2026-12-20" })
	add(placeTile{Service: "height", Z: 3}, nil, func(r *placeRecord) { r.Missing = true })
	return place
}

func (p *placeTestPlace) body(i int) ([]byte, error) { return p.bodies[i], nil }

func (p *placeTestPlace) frame(t *testing.T) []byte {
	t.Helper()
	data, err := json.Marshal(p.placeHeader)
	if err != nil {
		t.Fatal(err)
	}
	frame := append(binary.LittleEndian.AppendUint32(nil, uint32(len(data))), data...)
	return append(frame, bytes.Join(p.bodies, nil)...)
}

func (p *placeTestPlace) save(t *testing.T, d *placeDisk) {
	t.Helper()
	if err := d.publish(context.Background(), p.placeHeader, p.body, placeTestGate); err != nil {
		t.Fatalf("publish: %v", err)
	}
}

func placeTestGate(commit func() error) error { return commit() }

type placeTestDisk struct {
	*placeDisk
	root, path string // the daemon directory and the cache in it
}

func newPlaceTestDisk(t *testing.T) *placeTestDisk {
	t.Helper()
	root := wstestutil.CanonicalTempDir(t)
	d := &placeTestDisk{root: root, path: filepath.Join(root, placeDiskDir)}
	wstestutil.CloseBeforeTempDir(t, func() error {
		if d.placeDisk != nil {
			d.close()
		}
		return nil
	})
	d.restart(t, placeTable.Limits)
	return d
}

func (d *placeTestDisk) restart(t *testing.T, limits placeLimits) {
	t.Helper()
	if d.placeDisk != nil {
		d.close()
	}
	var err error
	if d.placeDisk, err = openPlaceDisk(d.root, limits); err != nil {
		t.Fatal(err)
	}
}

// files returns the content of the cache and holds its size against the count.
func (d *placeTestDisk) files(t *testing.T) map[string]string {
	t.Helper()
	files, total := d.read(t)
	if d.used != total {
		t.Errorf("the cache counts %d bytes, and %d are on disk", d.used, total)
	}
	return files
}

func (d *placeTestDisk) read(t *testing.T) (map[string]string, int64) {
	t.Helper()
	entries, err := os.ReadDir(d.path)
	if err != nil {
		t.Fatal(err)
	}
	files, total := map[string]string{}, int64(0)
	for _, entry := range entries {
		path := filepath.Join(d.path, entry.Name())
		if filepath.Ext(path) == ".part" {
			// Windows refuses to read a file the writer holds open, and its
			// directory entry can report an old size.
			info, err := os.Lstat(path)
			if err != nil {
				t.Fatal(err)
			}
			files[entry.Name()] = ""
			total += info.Size()
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
		total += int64(len(data))
	}
	return files, total
}

func (d *placeTestDisk) wantPlaces(t *testing.T, places ...*placeTestPlace) {
	t.Helper()
	var want []placeEntry
	for _, place := range places {
		want = append(want, *place.Entry)
		stream, length, err := d.open(place.Entry.ID)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		data, err := io.ReadAll(stream)
		stream.Close()
		if err != nil || !bytes.Equal(data, place.frame(t)) || length != int64(len(data)) {
			t.Errorf("open returned %d of %d bytes that differ from the place (%v)", len(data), length, err)
		}
	}
	if got := d.catalog(); !slices.Equal(got, want) {
		t.Errorf("catalog = %+v, want %+v", got, want)
	}
}

func TestSceneryPlaceCacheID(t *testing.T) {
	base := placeID(placePoint{Lat: 0, Lon: -180})
	for _, eye := range []placePoint{{0, 180}, {0, 179.9999996}, {0, -180.0000004}, {math.Copysign(0, -1), 180}, {-0.0000004, 180}} {
		if placeID(eye) != base {
			t.Errorf("%v has an ID of its own", eye)
		}
	}
	if !placeSearchForm.MatchString(base) {
		t.Errorf("ID %q is not 32 hexadecimal digits", base)
	}
	seen := map[string]placePoint{}
	for _, eye := range []placePoint{{0, 180}, {0, 0}, {0, 179.999999}, {0, -179.999999}, {0.000001, 0}, {-0.000001, 0}, {1, 2}, {2, 1}} {
		if other, taken := seen[placeID(eye)]; taken {
			t.Errorf("%v and %v share an ID", eye, other)
		}
		seen[placeID(eye)] = eye
	}
}

func TestSceneryPlaceCachePublish(t *testing.T) {
	d := newPlaceTestDisk(t)
	newer := newPlaceTestPlace(placePoint{Lat: 1, Lon: 2}, 9, 100_000)
	older := newPlaceTestPlace(placePoint{Lat: 3, Lon: 4}, 5, 300)
	newer.save(t, d.placeDisk)
	older.save(t, d.placeDisk)
	d.wantPlaces(t, newer, older)
	d.restart(t, placeTable.Limits)
	d.wantPlaces(t, newer, older)
	before := d.files(t)

	if _, _, err := d.open(placeID(placePoint{})); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an unknown ID gave %v", err)
	}
	if _, _, err := d.open("../" + newer.Entry.ID); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a path gave %v", err)
	}

	// The same place again, by a later move: no byte is read or written.
	again := newPlaceTestPlace(placePoint{Lat: 1, Lon: 2}, 9, 100_000)
	again.Entry.Completed, again.Look.Generation = placeTestTime(30), 77
	noBody := func(int) ([]byte, error) { return nil, errors.New("no body is needed") }
	if err := d.publish(context.Background(), again.placeHeader, noBody, placeTestGate); err != nil {
		t.Errorf("publishing an unchanged place: %v", err)
	}
	refused := errors.New("superseded")
	if err := d.publish(context.Background(), again.placeHeader, noBody, func(func() error) error { return refused }); err != refused {
		t.Errorf("an unchanged place passed its gate: %v", err)
	}
	if after := d.files(t); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Error("reads or an unchanged place changed the cache")
	}

	// A turn at the same eye replaces the place.
	turned := newPlaceTestPlace(placePoint{Lat: 1, Lon: 2}, 3, 50)
	turned.Entry.View.Bearing = 200
	turned.save(t, d.placeDisk)
	d.wantPlaces(t, older, turned)
	d.restart(t, placeTable.Limits)
	d.wantPlaces(t, older, turned)
	if files := d.files(t); len(files) != 2 {
		t.Errorf("%d files for 2 places", len(files))
	}

	if runtime.GOOS != "windows" {
		for path, want := range map[string]fs.FileMode{d.path: 0o700, filepath.Join(d.path, placeFileName(older.Entry.ID, "place")): 0o600} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
				t.Errorf("%s has mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
			}
		}
	}
}

func TestSceneryPlaceCacheLimits(t *testing.T) {
	d := newPlaceTestDisk(t)
	places := make([]*placeTestPlace, 5)
	for i := range places {
		places[i] = newPlaceTestPlace(placePoint{Lat: float64(i)}, i, 10_000)
	}
	for _, i := range []int{1, 0, 2} { // saved out of their order of completion
		places[i].save(t, d.placeDisk)
	}
	limits := placeTable.Limits
	limits.DiskEntries = 3
	d.restart(t, limits)
	places[3].save(t, d.placeDisk)
	d.wantPlaces(t, places[3], places[2], places[1])

	// Bytes: tiles and an unfinished file push out the oldest, one by one.
	limits.DiskBytes = int(d.used) + 5000
	d.restart(t, limits)
	if err := d.stage(placeTestSearch, 0, make([]byte, 5000)); err != nil {
		t.Fatal(err)
	}
	d.wantPlaces(t, places[3], places[2], places[1])
	if err := d.stage(placeTestSearch, 1, []byte("x")); err != nil {
		t.Fatal(err)
	}
	d.wantPlaces(t, places[3], places[2])
	if err := d.publish(context.Background(), places[4].placeHeader, func(i int) ([]byte, error) {
		files, total := d.read(t)
		if total > d.used || d.used > int64(limits.DiskBytes) {
			t.Errorf("%d bytes on disk and %d counted with an unfinished file, limit %d", total, d.used, limits.DiskBytes)
		}
		partBytes := total
		for _, data := range files {
			partBytes -= int64(len(data))
		}
		if partBytes <= 0 {
			t.Errorf("unfinished file has %d bytes", partBytes)
		}
		if i == 0 {
			t.Logf("unfinished .part bytes during publish: %d", partBytes)
		}
		return places[4].bodies[i], nil
	}, placeTestGate); err != nil {
		t.Fatal(err)
	}

	// What cannot fit removes nothing.
	before := d.catalog()
	huge := newPlaceTestPlace(placePoint{Lat: 9}, 9, limits.DiskBytes)
	if err := d.publish(context.Background(), huge.placeHeader, huge.body, placeTestGate); !errors.Is(err, errPlaceDiskFull) {
		t.Errorf("a place larger than the cache gave %v", err)
	}
	if !slices.Equal(d.catalog(), before) {
		t.Error("a place that cannot fit removed another one")
	}

	limits.DiskEntries = 1
	d.restart(t, limits)
	d.wantPlaces(t, places[4])
	limits.DiskBytes = 100
	d.restart(t, limits)
	if files := d.files(t); len(files) != 0 || d.used != 0 {
		t.Errorf("%d files stay above a smaller limit", len(files))
	}
}

func TestSceneryPlaceCacheDamage(t *testing.T) {
	place := newPlaceTestPlace(placePoint{Lat: 1}, 1, 1000)
	other := newPlaceTestPlace(placePoint{Lat: 2}, 0, 1000)
	frame := place.frame(t)
	flip := func(at int) func([]byte) []byte {
		return func(data []byte) []byte { data[at] ^= 1; return data }
	}
	for name, test := range map[string]struct {
		damage func([]byte) []byte
		listed bool // found only when the bodies are read
	}{
		"length field": {flip(3), false},
		"header":       {flip(bytes.Index(frame, []byte(`"bearing":90`)) + 10), false},
		"body":         {flip(len(frame) - 100), true},
		"footer":       {flip(len(frame)), false},
		"cut short":    {func(data []byte) []byte { return data[:len(data)-1] }, false},
		"too long":     {func(data []byte) []byte { return append(data, 0) }, false},
		"no content":   {func([]byte) []byte { return nil }, false},
		"another place": {func([]byte) []byte {
			frame, _ := encodePlaceHeader(other.placeHeader)
			sum := sha256.Sum256(frame)
			return append(other.frame(t), sum[:]...)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newPlaceTestDisk(t)
			place.save(t, d.placeDisk)
			path := filepath.Join(d.path, placeFileName(place.Entry.ID, "place"))
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data = test.damage(data)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 { // while running, and after a restart
				if _, _, err := d.open(place.Entry.ID); !errors.Is(err, errPlaceDamaged) {
					t.Errorf("open gave %v", err)
				}
				d.restart(t, placeTable.Limits)
			}
			if listed := len(d.catalog()) == 1; listed != test.listed {
				t.Errorf("listed = %v, want %v", listed, test.listed)
			}
			if files := d.files(t); len(files) != 1 || files[filepath.Base(path)] != string(data) {
				t.Error("a damaged file was changed")
			}
			place.save(t, d.placeDisk) // a new pick replaces it, even an equal one
			d.wantPlaces(t, place)
			d.files(t)
		})
	}
}

func TestSceneryPlaceCacheInterrupted(t *testing.T) {
	d := newPlaceTestDisk(t)
	old := newPlaceTestPlace(placePoint{Lat: 1}, 1, 1000)
	old.save(t, d.placeDisk)
	before := fmt.Sprint(d.files(t))
	turn := newPlaceTestPlace(placePoint{Lat: 1}, 2, 2000)
	failure := errors.New("no such input")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var late func() error

	for _, test := range []struct {
		name string
		ctx  context.Context
		read func(int) ([]byte, error)
		gate func(func() error) error
		want error
	}{
		{"an input fails", ctx, func(i int) ([]byte, error) {
			if i == 1 {
				return nil, failure
			}
			return turn.body(i)
		}, nil, failure},
		{"an input differs", ctx, func(int) ([]byte, error) { return make([]byte, 2000), nil }, nil, errPlaceDamaged},
		{"the gate refuses", ctx, turn.body, func(func() error) error { return failure }, failure},
		{"the gate forgets to commit", ctx, turn.body, func(commit func() error) error { late = commit; return nil }, errPlaceGate},
		{"cancelled before the commit", ctx, turn.body, func(commit func() error) error { cancel(); return commit() }, context.Canceled},
		{"cancelled before the inputs", ctx, turn.body, nil, context.Canceled},
	} {
		if test.gate == nil {
			test.gate = func(func() error) error { t.Errorf("%s: the gate ran", test.name); return nil }
		}
		if err := d.publish(test.ctx, turn.placeHeader, test.read, test.gate); !errors.Is(err, test.want) {
			t.Errorf("%s: publish gave %v, want %v", test.name, err, test.want)
		}
		if fmt.Sprint(d.files(t)) != before {
			t.Fatalf("%s: the cache changed", test.name)
		}
	}
	if err := late(); err == nil {
		t.Error("a commit after the gate had ended succeeded")
	}
	d.wantPlaces(t, old)

	// Room for a turn is never made by removing the place that it replaces.
	limits := placeTable.Limits
	limits.DiskBytes = int(d.used) + 100
	d.restart(t, limits)
	if err := d.publish(context.Background(), turn.placeHeader, turn.body, placeTestGate); !errors.Is(err, errPlaceDiskFull) {
		t.Errorf("a turn without room gave %v", err)
	}
	d.wantPlaces(t, old)

	// A rename that fails leaves nothing behind.
	d.restart(t, placeTable.Limits)
	next := newPlaceTestPlace(placePoint{Lat: 5}, 3, 10)
	blocker := filepath.Join(d.path, placeFileName(next.Entry.ID, "place"))
	if err := os.MkdirAll(filepath.Join(blocker, "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.publish(context.Background(), next.placeHeader, next.body, placeTestGate); err == nil {
		t.Error("a place replaced a directory")
	}
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(d.files(t)) != before {
		t.Error("a failed rename changed the cache")
	}
}

func TestSceneryPlaceCacheForeignFiles(t *testing.T) {
	d := newPlaceTestDisk(t)
	place := newPlaceTestPlace(placePoint{Lat: 1}, 1, 100)
	place.save(t, d.placeDisk)
	if err := d.stage(placeTestSearch, 2999, []byte("tile")); err != nil {
		t.Fatal(err)
	}
	foreign := []string{
		fmt.Sprintf("%s.v%d.place", placeTestSearch, placeTable.Version+1),
		fmt.Sprintf("%s-1.v%d.tile", placeTestSearch, placeTable.Version+1),
		"notes.txt",
	}
	for _, name := range append(foreign, placeFileName(placeTestSearch, "part")) {
		if err := os.WriteFile(filepath.Join(d.path, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(d.root, "outside")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := newPlaceTestPlace(placePoint{Lat: 2}, 2, 100)
	link := filepath.Join(d.path, placeFileName(linked.Entry.ID, "place"))
	links := os.Symlink(outside, link) == nil // not every Windows account may

	limits := placeTable.Limits
	limits.DiskEntries, limits.DiskBytes = 1, int(place.size(t))
	d.restart(t, limits)
	d.wantPlaces(t, place)
	if links {
		if _, _, err := d.open(linked.Entry.ID); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a link opened with %v", err)
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	}
	var names []string
	entries, err := os.ReadDir(d.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	want := append(foreign, placeFileName(place.Entry.ID, "place"))
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("after a restart the cache has %v, want %v", names, want)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "outside" {
		t.Errorf("a file outside the cache has %q (%v)", data, err)
	}

	if !links {
		return
	}
	// A file swapped for a link while running is not followed either.
	file := filepath.Join(d.path, placeFileName(place.Entry.ID, "place"))
	if err := errors.Join(os.Rename(file, outside), os.Symlink(outside, file)); err != nil {
		t.Fatal(err)
	}
	if stream, _, err := d.open(place.Entry.ID); err == nil {
		stream.Close()
		t.Error("a place was read through a link")
	}
	// Nor is a link in place of the whole cache.
	root := t.TempDir()
	if err := os.Symlink(d.path, filepath.Join(root, placeDiskDir)); err != nil {
		t.Fatal(err)
	}
	if linked, err := openPlaceDisk(root, placeTable.Limits); err == nil {
		linked.close()
		t.Error("the cache opened through a link")
	}
}

func (p *placeTestPlace) size(t *testing.T) int64 {
	return int64(len(p.frame(t)) + sha256.Size)
}

func TestSceneryPlaceCacheHeaders(t *testing.T) {
	d := newPlaceTestDisk(t)
	for name, change := range map[string]func(p *placeTestPlace){
		"another version":      func(p *placeTestPlace) { p.Version++ },
		"no entry":             func(p *placeTestPlace) { p.Entry = nil },
		"no look":              func(p *placeTestPlace) { p.Look = nil },
		"no records":           func(p *placeTestPlace) { p.Records = nil },
		"no credits":           func(p *placeTestPlace) { p.Credits = nil },
		"one credit":           func(p *placeTestPlace) { p.Credits = p.Credits[:1] },
		"the ID of the point":  func(p *placeTestPlace) { p.Entry.ID = placeID(p.Entry.Point) },
		"a latitude too far":   func(p *placeTestPlace) { p.Look.Point.Lat = 90.1 },
		"no number":            func(p *placeTestPlace) { p.Entry.View.Altitude = math.NaN() },
		"a negative distance":  func(p *placeTestPlace) { p.Entry.View.Far = -1 },
		"an invalid look":      func(p *placeTestPlace) { p.Look.View = &placeView{HalfAngle: 181} },
		"no completion":        func(p *placeTestPlace) { p.Entry.Completed = "" },
		"a local time":         func(p *placeTestPlace) { p.Entry.Completed = "2026-12-27T12:00:00.000+09:00" },
		"another settlement":   func(p *placeTestPlace) { p.Entry.Settlement = "absent" },
		"a header too large":   func(p *placeTestPlace) { p.Credits[0] = strings.Repeat("x", placeHeaderBytes) },
		"the same tile twice":  func(p *placeTestPlace) { p.Records[2].Tile = p.Records[0].Tile },
		"no such tile":         func(p *placeTestPlace) { p.Records[0].Tile.X = -1 },
		"no content":           func(p *placeTestPlace) { p.Records[2].Missing = false },
		"content too large":    func(p *placeTestPlace) { p.Records[0].Length = placeTable.Limits.TileBytes + 1 },
		"missing with content": func(p *placeTestPlace) { p.Records[0].Missing = true },
		"empty heights":        func(p *placeTestPlace) { p.Records[0].Empty = true },
		"another encoding":     func(p *placeTestPlace) { p.Records[0].Encoding = "br" },
		"no hash":              func(p *placeTestPlace) { p.Records[0].SHA256 = "" },
		"no retrieval time":    func(p *placeTestPlace) { p.Records[0].Retrieved = "" },
		"an invalid date":      func(p *placeTestPlace) { p.Records[1].Date = "2026-02-30" },
	} {
		place := newPlaceTestPlace(placePoint{Lat: 1}, 1, 100)
		change(place)
		err := d.publish(context.Background(), place.placeHeader, func(int) ([]byte, error) {
			t.Errorf("%s: an input was read", name)
			return nil, nil
		}, placeTestGate)
		if err == nil {
			t.Errorf("%s: the place was saved", name)
		}
	}
	if files := d.files(t); len(files) != 0 {
		t.Errorf("%d files after refusals", len(files))
	}
}

// The caller holds its own lock around the tile calls and in the gate, and the
// inputs of a place come from the staged tiles.
func TestSceneryPlaceCacheParallel(t *testing.T) {
	d := newPlaceTestDisk(t)
	limits := placeTable.Limits
	limits.DiskEntries = 2
	d.restart(t, limits)
	var caller sync.Mutex
	var all sync.WaitGroup
	for worker := range limits.Parallel {
		all.Add(1)
		go func() {
			defer all.Done()
			search := fmt.Sprintf("%032x", worker)
			for round := range 8 {
				place := newPlaceTestPlace(placePoint{Lat: float64((worker + round) % 3)}, worker*8+round, 5000)
				caller.Lock()
				err := d.stage(search, 0, place.bodies[0])
				caller.Unlock()
				if err != nil {
					t.Errorf("stage: %v", err)
				}
				err = d.publish(context.Background(), place.placeHeader, func(i int) ([]byte, error) {
					if i == 0 {
						return d.load(search, 0, place.Records[0])
					}
					return place.bodies[i], nil
				}, func(commit func() error) error {
					caller.Lock()
					defer caller.Unlock()
					return commit()
				})
				// With two places, all of them can be on their way at once.
				if err != nil && !errors.Is(err, errPlaceDiskFull) {
					t.Errorf("publish: %v", err)
				}
				for _, entry := range d.catalog() {
					if stream, _, err := d.open(entry.ID); err == nil {
						stream.Close()
					} else if !errors.Is(err, fs.ErrNotExist) {
						t.Errorf("open: %v", err)
					}
				}
				if err := d.discard(search); err != nil {
					t.Errorf("discard: %v", err)
				}
			}
		}()
	}
	all.Wait()
	if files := d.files(t); len(files) != len(d.catalog()) || len(files) == 0 || len(files) > 2 || len(d.pending) != 0 {
		t.Errorf("%d files, %d places and %d unfinished", len(files), len(d.catalog()), len(d.pending))
	}
}

func TestSceneryPlaceStage(t *testing.T) {
	d := newPlaceTestDisk(t)
	place := newPlaceTestPlace(placePoint{}, 1, 1000)
	body, record := place.bodies[0], place.Records[0]
	other := strings.Repeat("f", 32)
	for _, search := range []string{placeTestSearch, other} {
		if err := d.stage(search, 0, body); err != nil {
			t.Fatal(err)
		}
	}
	if data, err := d.load(placeTestSearch, 0, record); err != nil || !bytes.Equal(data, body) {
		t.Errorf("load gave %d bytes and %v", len(data), err)
	}
	if len(d.catalog()) != 0 {
		t.Error("a tile is listed as a place")
	}
	before := fmt.Sprint(d.files(t))
	for name, err := range map[string]error{
		"a second tile of that number": d.stage(placeTestSearch, 0, body),
		"a negative number":            d.stage(placeTestSearch, -1, body),
		"a number too high":            d.stage(placeTestSearch, placeTable.Limits.Requests, body),
		"a path as search":             d.stage("../"+placeTestSearch[3:], 1, body),
		"a tile too large":             d.stage(placeTestSearch, 1, make([]byte, placeTable.Limits.TileBytes+1)),
	} {
		if err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if _, err := d.load(placeTestSearch, 0, place.Records[1]); !errors.Is(err, errPlaceDamaged) {
		t.Errorf("another record gave %v", err)
	}
	if _, err := d.load(placeTestSearch, 1, record); !errors.Is(err, errPlaceStage) {
		t.Errorf("an unknown tile gave %v", err)
	}
	if fmt.Sprint(d.files(t)) != before {
		t.Error("refused calls changed the cache")
	}
	damaged := bytes.Clone(body)
	damaged[500]++
	if err := os.WriteFile(filepath.Join(d.path, placeStageName(placeTestSearch, 0)), damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.load(placeTestSearch, 0, record); !errors.Is(err, errPlaceDamaged) {
		t.Errorf("a damaged tile gave %v", err)
	}

	for range 2 {
		if err := d.discard(placeTestSearch); err != nil {
			t.Errorf("discard: %v", err)
		}
	}
	if _, err := d.load(placeTestSearch, 0, record); !errors.Is(err, errPlaceStage) {
		t.Errorf("a discarded tile gave %v", err)
	}
	if _, err := d.load(other, 0, record); err != nil || len(d.files(t)) != 1 {
		t.Errorf("discarding one search touched another (%v)", err)
	}
	d.restart(t, placeTable.Limits)
	if files := d.files(t); len(files) != 0 {
		t.Errorf("%d tiles outlive a restart", len(files))
	}
}

func TestSceneryPlaceStageFailedWrite(t *testing.T) {
	d := newPlaceTestDisk(t)
	blocker := filepath.Join(d.path, placeStageName(placeTestSearch, 0))
	if err := os.MkdirAll(filepath.Join(blocker, "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.stage(placeTestSearch, 0, []byte("tile")); err == nil {
		t.Error("a tile replaced a directory")
	}
	if err := d.discard(placeTestSearch); err == nil || d.used != 4 {
		t.Errorf("a name that stays taken gave %v, and %d bytes count", err, d.used)
	}
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	if err := d.discard(placeTestSearch); err != nil || len(d.files(t)) != 0 || len(d.stages) != 0 {
		t.Errorf("discarding again gave %v", err)
	}
}

// A search can end while one of its tiles is being written.
func TestSceneryPlaceStageDiscardedWhileWriting(t *testing.T) {
	d := newPlaceTestDisk(t)
	place := newPlaceTestPlace(placePoint{}, 1, 1000)
	stage, err := d.beginStage(placeTestSearch, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.path, placeStageName(placeTestSearch, 0)), place.bodies[0], 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.load(placeTestSearch, 0, place.Records[0]); !errors.Is(err, errPlaceStage) {
		t.Errorf("an unfinished tile gave %v", err)
	}
	if err := d.discard(placeTestSearch); err != nil {
		t.Error(err)
	}
	if len(d.files(t)) != 1 {
		t.Error("discard removed a tile from under its writer")
	}
	if err := d.stage(placeTestSearch, 1, place.bodies[0]); !errors.Is(err, errPlaceStage) {
		t.Errorf("storing for an ended search gave %v", err)
	}
	if err := d.endStage(placeTestSearch, stage, 0, nil); !errors.Is(err, errPlaceStage) {
		t.Errorf("the writer of an ended search got %v", err)
	}
	if files := d.files(t); len(files) != 0 || d.used != 0 || len(d.stages) != 0 {
		t.Errorf("%d tiles and %d bytes stay", len(files), d.used)
	}
}
