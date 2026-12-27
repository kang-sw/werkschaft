package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// placeTestGateway stands in for both services. It answers at once, except for
// keys that a test holds.
type placeTestGateway struct {
	now  func() time.Time
	size int

	mu            sync.Mutex
	calls         map[placeKey]int
	running, peak int
	wire          int // body bytes sent in total
	largest       int // largest sum of the bytes that running requests may take
	allowed       int
	holds         map[placeKey]*placeTestHold
	fails         map[placeKey]error
	missing       map[placeKey]bool
}

// placeTestHold keeps one request waiting until release or its cancellation.
type placeTestHold struct {
	arrived, canceled, release chan struct{}
	stubborn                   bool // answers although it was canceled
}

func (g *placeTestGateway) hold(key placeKey) *placeTestHold {
	g.mu.Lock()
	defer g.mu.Unlock()
	hold := &placeTestHold{arrived: make(chan struct{}), canceled: make(chan struct{}), release: make(chan struct{})}
	g.holds[key] = hold
	return hold
}

func (g *placeTestGateway) fetch(ctx context.Context, key placeKey, most int) (placePayload, int, error) {
	g.mu.Lock()
	g.calls[key]++
	g.running++
	g.allowed += most
	g.peak, g.largest = max(g.peak, g.running), max(g.largest, g.wire+g.allowed)
	hold := g.holds[key]
	delete(g.holds, key)
	g.mu.Unlock()
	canceled := false
	if hold != nil {
		close(hold.arrived)
		select {
		case <-hold.release:
		case <-ctx.Done():
			close(hold.canceled)
			canceled = true
			if hold.stubborn {
				<-hold.release
			}
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	size := min(g.size, most)
	g.running--
	g.allowed -= most
	g.wire += size
	switch {
	case canceled && !hold.stubborn:
		return placePayload{}, size, ctx.Err()
	case g.fails[key] != nil:
		return placePayload{}, size, g.fails[key]
	case key.Metadata:
		return placePayload{Revision: placeTestRevision}, size, nil
	case g.size > most:
		return placePayload{}, size, errPlaceFetchTooLarge
	}
	fetcher, body, date := &placeFetcher{now: g.now}, placeTestBytes(key.Tile, size), ""
	if key.Tile.Service == placeMapService {
		date = "2026-12-20"
	}
	if g.missing[key] {
		body = nil
	}
	payload := fetcher.payload(key.Tile, date, "", body)
	payload.Record.Missing = g.missing[key]
	return payload, size, nil
}

func (g *placeTestGateway) count(tiles ...placeTile) (calls int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, tile := range tiles {
		calls += g.calls[placeTestKey(tile)]
	}
	return calls
}

func (g *placeTestGateway) total() (calls int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, n := range g.calls {
		calls += n
	}
	return calls
}

func placeTestBytes(tile placeTile, size int) []byte {
	return bytes.Repeat([]byte(fmt.Sprintf("%s/%d/%d/%d ", tile.Service, tile.Z, tile.X, tile.Y)), size)[:size]
}

func placeTestKey(tile placeTile) placeKey {
	return (&placeSearch{revision: placeTestRevision}).key(tile)
}

func placeTestMaps(from, count int) (tiles []placeTile) {
	for x := from; x < from+count; x++ {
		tiles = append(tiles, placeTile{Service: "map", Z: 12, X: x})
	}
	return tiles
}

func placeTestHeights(from, count int) (tiles []placeTile) {
	for x := from; x < from+count; x++ {
		tiles = append(tiles, placeTile{Service: "height", Z: 11, X: x})
	}
	return tiles
}

// placeTestSearches is a manager with a fake clock and fake services.
type placeTestSearches struct {
	*placeManager
	t     *testing.T
	clock *fakeGuideClock
	net   *placeTestGateway
	files *placeTestDisk
}

func newPlaceTestSearches(t *testing.T, change func(*placeLimits)) *placeTestSearches {
	t.Helper()
	limits := placeTable.Limits
	if change != nil {
		change(&limits)
	}
	files, clock := newPlaceTestDisk(t), newFakeGuideClock()
	net := &placeTestGateway{
		now: clock.Now, size: 100, calls: map[placeKey]int{}, holds: map[placeKey]*placeTestHold{},
		fails: map[placeKey]error{}, missing: map[placeKey]bool{},
	}
	m := newPlaceManager(files.placeDisk, net.fetch, limits)
	m.clock = clock
	t.Cleanup(m.shutdown)
	return &placeTestSearches{m, t, clock, net, files}
}

func (m *placeTestSearches) must(cmd placeCommand) placeReply {
	m.t.Helper()
	reply, err := m.execute(context.Background(), cmd)
	if err != nil {
		m.t.Fatalf("%s: %v", cmd.Op, err)
	}
	return reply
}

func (m *placeTestSearches) refuse(name string, want error, cmd placeCommand) {
	m.t.Helper()
	if _, err := m.execute(context.Background(), cmd); !errors.Is(err, want) {
		m.t.Errorf("%s gave %v, want %v", name, err, want)
	}
}

type placeTestResult struct {
	reply placeReply
	err   error
}

// start runs a command that waits for something.
func (m *placeTestSearches) start(ctx context.Context, cmd placeCommand) <-chan placeTestResult {
	result := make(chan placeTestResult, 1)
	go func() {
		reply, err := m.execute(ctx, cmd)
		result <- placeTestResult{reply, err}
	}()
	return result
}

func (m *placeTestSearches) wait(name string, want error, result <-chan placeTestResult) placeReply {
	m.t.Helper()
	got, _ := wstestutil.WaitSignalOr(m.t, name, nil, result)
	if !errors.Is(got.err, want) {
		m.t.Errorf("%s gave %v, want %v", name, got.err, want)
	}
	return got.reply
}

// until waits for a state that only the lock of the manager can show.
func (m *placeTestSearches) until(name string, reached func() bool) {
	m.t.Helper()
	wstestutil.Wait(m.t, name, func() (bool, string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return reached(), fmt.Sprintf("%d requests, %d waiting", m.active, len(m.queue))
	})
}

func (m *placeTestSearches) open() string {
	m.t.Helper()
	return m.must(placeCommand{Op: "open"}).Search
}

func placeTestLook(search string, generation int64, keep ...placeTile) placeCommand {
	return placeCommand{Op: "look", Search: search, Look: &placeLook{Generation: generation, Point: placePoint{Lat: 37.2, Lon: 128.5}}, Keep: keep}
}

func placeTestBatch(search string, generation int64, tiles ...placeTile) placeCommand {
	return placeCommand{Op: "batch", Search: search, Generation: generation, Tiles: tiles}
}

func placeTestConfirm(search string, generation int64) placeCommand {
	view := newPlaceTestPlace(placePoint{Lat: 37.2, Lon: 128.5}, 0, 1).Entry.View
	return placeCommand{Op: "confirm", Search: search, Generation: generation, View: &view, Settlement: "present", Version: 1}
}

// settle leads a new look to the point where the other tiles may follow.
func (m *placeTestSearches) settle(search string, generation int64, tiles ...placeTile) {
	m.t.Helper()
	m.must(placeTestLook(search, generation))
	m.must(placeTestBatch(search, generation, tiles...))
	m.must(placeCommand{Op: "batch", Search: search, Generation: generation, SketchDone: true})
	m.must(placeCommand{Op: "settle", Search: search, Generation: generation})
}

// quiet waits until nothing runs and holds the counters against what is there.
func (m *placeTestSearches) quiet() {
	m.t.Helper()
	m.until("the end of all work", func() bool { return m.active == 0 && len(m.works) == 0 })
	m.mu.Lock()
	defer m.mu.Unlock()
	hot := 0
	for at := m.hot.Front(); at != nil; at = at.Next() {
		hot += len(at.Value.(*placeHeld).bytes)
	}
	if hot != m.bytes || hot > m.limits.HotBytes || m.hot.Len() > m.limits.HotEntries || len(m.queue) != 0 {
		m.t.Errorf("%d hot bytes, %d counted, in %d tiles, and %d requests wait", hot, m.bytes, m.hot.Len(), len(m.queue))
	}
	for _, s := range m.searches {
		if s.reserved != 0 || s.pins != 0 {
			m.t.Errorf("a quiet search has %d reserved bytes and %d pins", s.reserved, s.pins)
		}
	}
	m.files.files(m.t)
}

func TestSceneryPlaceSearchPublishes(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search := m.open()
	if !placeSearchForm.MatchString(search) || m.net.total() != 0 {
		t.Errorf("open gave %q after %d requests", search, m.net.total())
	}
	near, ground := placeTestMaps(0, 3), placeTestHeights(0, 3)
	gap := ground[1]
	m.net.missing[placeTestKey(gap)] = true

	// A tile of an older look does not belong to the place.
	m.must(placeTestLook(search, 4))
	m.must(placeTestBatch(search, 4, near[2], ground[2]))
	m.settle(search, 9, near[0], ground[0])
	reply := m.must(placeTestBatch(search, 9, gap, near[1]))
	if len(reply.Batch) != 2 || !reply.Batch[0].Record.Missing || !bytes.Equal(reply.Batch[1].Bytes, placeTestBytes(near[1], 100)) {
		t.Errorf("the batch gave %+v", reply.Batch)
	}
	first := *m.must(placeTestConfirm(search, 9)).Entry
	if got := m.disk.catalog(); len(got) != 1 || got[0] != first || first.Completed != m.clock.Now().Format(placeTimeLayout) || first.ID != placeID(first.View.Eye) {
		t.Errorf("confirmed %+v, saved %+v", first, got)
	}
	stream, _, err := m.disk.open(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	frame, err := io.ReadAll(stream)
	stream.Close()
	if err != nil {
		t.Fatal(err)
	}
	var header placeHeader
	if err := json.NewDecoder(bytes.NewReader(frame[placePrefixBytes:])).Decode(&header); err != nil {
		t.Fatal(err)
	}
	var got []placeTile
	for _, record := range header.Records {
		got = append(got, record.Tile)
	}
	if want := []placeTile{ground[0], gap, near[0], near[1]}; !slices.Equal(got, want) {
		t.Errorf("the place holds %v, want %v", got, want)
	}
	if header.Look.Generation != 9 || header.Look.View != nil || !slices.Equal(header.Credits, []string{placeTable.Map.Credit, placeTable.Height.Credit}) {
		t.Errorf("the place has the look %+v and the credits %q", header.Look, header.Credits)
	}
	m.refuse("a second confirm", errPlaceOrder, placeTestConfirm(search, 9))

	// The search goes on. The same place again keeps its completion time.
	m.clock.Advance(time.Minute)
	m.settle(search, 10, near[1], ground[0], near[0], gap)
	if again := *m.must(placeTestConfirm(search, 10)).Entry; again != first {
		t.Errorf("confirming the same place again gave %+v, want %+v", again, first)
	}
	if calls := m.net.total(); calls != 1+3+3 {
		t.Errorf("%d requests for 6 tiles and the metadata", calls)
	}
	m.must(placeCommand{Op: "close", Search: search})
	m.refuse("a closed search", errPlaceGone, placeTestLook(search, 11))
	m.quiet()
	if files := m.files.files(t); len(files) != 1 {
		t.Errorf("%d files after the search", len(files))
	}
}

// A tile that another search has paid for costs a search nothing, so a place
// can hold more than its search fetched. The page reads no place whose bodies
// pass the wire limit.
func TestSceneryPlaceSearchSavedSize(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.WireBytes = 300 })
	payer, search := m.open(), m.open()
	near, ground := placeTestMaps(0, 1)[0], placeTestHeights(0, 3)
	m.settle(payer, 1, near, ground[0])

	// Bodies of exactly the limit.
	m.settle(search, 1, near, ground[0], ground[1])
	first := *m.must(placeTestConfirm(search, 1)).Entry
	saved := func() []byte {
		t.Helper()
		stream, _, err := m.disk.open(first.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		frame, err := io.ReadAll(stream)
		if err != nil {
			t.Fatal(err)
		}
		return frame
	}
	before := saved()

	// One tile more for the same eye: the search can still pay for it.
	m.clock.Advance(time.Minute)
	m.settle(search, 2, near, ground[0], ground[1], ground[2])
	_, err := m.execute(context.Background(), placeTestConfirm(search, 2))
	if err == nil || placeErrorStatus(err) != http.StatusRequestEntityTooLarge || err.Error() != "the saved place is too large" {
		t.Errorf("a place past the limit gave %v", err)
	}
	if got := m.disk.catalog(); len(got) != 1 || got[0] != first || !bytes.Equal(saved(), before) {
		t.Errorf("the saved places are %+v, want the unchanged %+v", got, first)
	}
	m.quiet()
}

func TestSceneryPlaceSearchOrder(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search := m.open()
	near, ground := placeTestMaps(0, 1)[0], placeTestHeights(0, 1)[0]
	done := func(generation int64) placeCommand {
		return placeCommand{Op: "batch", Search: search, Generation: generation, SketchDone: true}
	}
	settle := func(generation int64) placeCommand {
		return placeCommand{Op: "settle", Search: search, Generation: generation}
	}
	m.refuse("a batch without a look", errPlaceOrder, placeTestBatch(search, 1, near))
	m.must(placeTestLook(search, 5))
	m.refuse("the same generation", errPlaceStale, placeTestLook(search, 5))
	m.refuse("an older generation", errPlaceStale, placeTestLook(search, 4))
	m.refuse("a batch of another look", errPlaceStale, placeTestBatch(search, 6, near))
	m.refuse("a sketch without tiles", errPlaceOrder, done(5))
	m.must(placeTestBatch(search, 5, near))
	m.refuse("a sketch without heights", errPlaceOrder, done(5))
	m.must(placeTestBatch(search, 5, ground))
	m.refuse("settling before the sketch", errPlaceOrder, settle(5))
	m.refuse("confirming a sketch in progress", errPlaceOrder, placeTestConfirm(search, 5))
	m.must(done(5))
	m.refuse("a second sketch", errPlaceOrder, done(5))
	m.refuse("a tile before settling", errPlaceOrder, placeTestBatch(search, 5, near))
	m.refuse("confirming a sketch", errPlaceOrder, placeTestConfirm(search, 5))
	m.must(settle(5))
	m.refuse("settling twice", errPlaceOrder, settle(5))
	elsewhere := placeTestConfirm(search, 5)
	elsewhere.View.Eye.Lat++
	m.refuse("a view from another eye", errPlaceInput, elsewhere)

	// A given view has to come back unchanged.
	given := placeTestLook(search, 6)
	given.Look.View = placeTestConfirm(search, 6).View
	m.must(given)
	m.must(placeTestBatch(search, 6, near, ground))
	m.must(done(6))
	m.must(settle(6))
	turned := placeTestConfirm(search, 6)
	turned.View.Bearing++
	m.refuse("another view", errPlaceInput, turned)

	// A failed tile ends the look, but not the search.
	other := placeTestHeights(1, 1)[0]
	m.net.fails[placeTestKey(other)] = errPlaceFetchRefused
	m.refuse("a refused tile", errPlaceFetchRefused, placeTestBatch(search, 6, other))
	m.refuse("confirming a failed look", errPlaceFailed, placeTestConfirm(search, 6))
	delete(m.net.fails, placeTestKey(other))
	m.settle(search, 7, near, ground, other)
	m.must(placeTestConfirm(search, 7))
	if calls := m.net.count(near, ground); calls != 2 {
		t.Errorf("%d requests for 2 tiles over 3 looks", calls)
	}
}

func TestSceneryPlaceSearchInput(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search := m.open()
	m.must(placeTestLook(search, 1))
	near := placeTestMaps(0, 12)
	view := func(change func(*placeView)) placeCommand {
		cmd := placeTestLook(search, 2)
		cmd.Look.View = placeTestConfirm(search, 2).View
		change(cmd.Look.View)
		return cmd
	}
	point := func(lat, lon float64) placeCommand {
		cmd := placeTestLook(search, 2)
		cmd.Look.Point = placePoint{Lat: lat, Lon: lon}
		return cmd
	}
	confirm := func(change func(*placeCommand)) placeCommand {
		cmd := placeTestConfirm(search, 1)
		change(&cmd)
		return cmd
	}
	for name, cmd := range map[string]placeCommand{
		"no operation":           {Search: search},
		"an unknown operation":   {Op: "fetch", Search: search, Generation: 1},
		"no search":              {Op: "abort"},
		"a path as search":       {Op: "abort", Search: "../" + search[3:]},
		"no look":                {Op: "look", Search: search},
		"generation 0":           placeTestLook(search, 0),
		"an unsafe generation":   placeTestLook(search, 1<<53),
		"too many kept tiles":    placeTestLook(search, 2, near...),
		"a kept tile twice":      placeTestLook(search, 2, near[0], near[0]),
		"an unknown kept tile":   placeTestLook(search, 2, placeTile{Service: "map", Z: 15}),
		"a point past the pole":  point(90.1, 0),
		"a point off the map":    point(85.06, 0),
		"a longitude of 181":     point(0, 181),
		"a point without number": point(math.NaN(), 0),
		"an eye off the map":     view(func(v *placeView) { v.Eye.Lat = -85.06 }),
		"a height below the sea": view(func(v *placeView) { v.Altitude = -12_001 }),
		"a bearing of 360":       view(func(v *placeView) { v.Bearing = 360 }),
		"a pitch of 91":          view(func(v *placeView) { v.Pitch = 91 }),
		"no angle":               view(func(v *placeView) { v.HalfAngle = 0 }),
		"no near distance":       view(func(v *placeView) { v.Near, v.NearRound = 0, 0 }),
		"near past far":          view(func(v *placeView) { v.Near = v.Far + 1 }),
		"far too far":            view(func(v *placeView) { v.Far = 200_001 }),
		"far without number":     view(func(v *placeView) { v.Far = math.Inf(1) }),
		"a wide far circle":      view(func(v *placeView) { v.FarRound = v.Far + 1 }),
		"a wide near circle":     view(func(v *placeView) { v.NearRound = v.FarRound + 1 }),
		"a batch without tiles":  placeTestBatch(search, 1),
		"too many tiles":         placeTestBatch(search, 1, near[:5]...),
		"a tile twice":           placeTestBatch(search, 1, near[0], near[0]),
		"an unknown service":     placeTestBatch(search, 1, placeTile{Service: "wind"}),
		"a tile off the map":     placeTestBatch(search, 1, near[0], placeTile{Service: "height", Z: 1, X: 2}),
		"tiles after the sketch": {Op: "batch", Search: search, Generation: 1, SketchDone: true, Tiles: near[:1]},
		"no view":                confirm(func(c *placeCommand) { c.View = nil }),
		"another settlement":     confirm(func(c *placeCommand) { c.Settlement = "absent" }),
		"another version":        confirm(func(c *placeCommand) { c.Version = 2 }),
	} {
		m.refuse(name, errPlaceInput, cmd)
	}
	m.refuse("an unknown search", errPlaceGone, placeTestLook(strings.Repeat("0", 32), 1))
	// The date line and a point at the pole that is seen from the map are fine.
	m.must(point(-85.05, -180))
	pole := view(func(*placeView) {})
	pole.Look.Generation, pole.Look.Point.Lat = 3, 90
	m.must(pole)
	if m.net.total() != 0 {
		t.Errorf("%d requests for refused input", m.net.total())
	}
}

func TestSceneryPlaceSearchErrors(t *testing.T) {
	secret := errors.New("dial tcp 192.0.2.7: /private/file")
	for err, want := range map[error]int{
		errPlaceInput: http.StatusBadRequest, errPlaceSearches: http.StatusTooManyRequests, errPlaceGone: http.StatusGone,
		errPlaceStale: http.StatusConflict, errPlaceClosed: http.StatusServiceUnavailable, os.ErrNotExist: http.StatusNotFound,
		context.DeadlineExceeded:                        http.StatusGatewayTimeout,
		fmt.Errorf("%w: %w", errPlaceDamaged, secret):   http.StatusNotFound,
		fmt.Errorf("%w: %w", errPlaceLost, secret):      http.StatusInsufficientStorage,
		fmt.Errorf("%w: %w", errPlaceDiskFull, secret):  http.StatusInsufficientStorage,
		fmt.Errorf("%w (%v)", errPlaceFetchBroken, 500): http.StatusBadGateway,
		secret: http.StatusInternalServerError,
	} {
		failure := placeFailure(err)
		if placeErrorStatus(err) != want || strings.Contains(failure.Error(), "192.0.2.7") {
			t.Errorf("%v became %d %q, want %d", err, failure.status, failure, want)
		}
	}
	m := newPlaceTestSearches(t, nil)
	search, tile := m.open(), placeTestHeights(0, 1)[0]
	m.net.fails[placeTestKey(tile)] = secret
	m.must(placeTestLook(search, 1))
	if _, err := m.execute(context.Background(), placeTestBatch(search, 1, tile)); placeErrorStatus(err) != http.StatusBadGateway || strings.Contains(err.Error(), "192.0.2.7") {
		t.Errorf("an unreachable service gave %v", err)
	}
}

// Both slots are taken while one search keeps moving for longer than any
// single look may fetch.
func TestSceneryPlaceSearchKeepsMoving(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.HotEntries = 5 })
	other, search := m.open(), m.open()
	m.refuse("a third search", errPlaceSearches, placeCommand{Op: "open"})
	ground := placeTestHeights(0, 10)
	m.must(placeTestLook(other, 1))
	for move := range 8 {
		generation := int64(move*3 + 1)
		m.must(placeTestLook(search, generation))
		for start := range 3 {
			tiles := append(placeTestMaps(move+start, 1), ground[(move+start*3)%9:][:2]...)
			for i, payload := range m.must(placeTestBatch(search, generation, tiles...)).Batch {
				if !bytes.Equal(payload.Bytes, placeTestBytes(tiles[i], 100)) {
					t.Errorf("move %d has wrong bytes for %v", move, tiles[i])
				}
			}
		}
		m.clock.Advance(15 * time.Second)
	}
	m.quiet()
	if all := append(placeTestMaps(0, 10), ground...); m.net.count(all...) != len(all) || m.net.total() != len(all)+1 {
		t.Errorf("%d requests for %d tiles and the metadata", m.net.total(), len(all))
	}
	m.mu.Lock()
	if s := m.searches[search]; s.requests != 21 || s.wire != 2100 {
		t.Errorf("the search counts %d requests and %d bytes over its moves", s.requests, s.wire)
	}
	m.mu.Unlock()
	// Input of the other search still finds its look, but no time to fetch.
	m.refuse("a look left alone", errPlaceLate, placeTestBatch(other, 1, ground[0]))
}

func TestSceneryPlaceSearchMoveCancels(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search, tiles := m.open(), placeTestHeights(0, 2)
	hold := m.net.hold(placeTestKey(tiles[0]))
	hold.stubborn = true
	m.must(placeTestLook(search, 1))
	old := m.start(context.Background(), placeTestBatch(search, 1, tiles[0]))
	wstestutil.WaitSignal(t, "the request", hold.arrived)
	m.must(placeTestLook(search, 2, tiles[1]))
	m.wait("the batch of the old look", errPlaceStale, old)
	wstestutil.WaitSignal(t, "its cancellation", hold.canceled)

	// The late reply is counted, but not used.
	close(hold.release)
	m.quiet()
	if m.mu.Lock(); len(m.tiles) != 0 || m.searches[search].wire != 100 {
		t.Errorf("a late reply left %d tiles and %d counted bytes", len(m.tiles), m.searches[search].wire)
	}
	m.mu.Unlock()
	m.must(placeTestBatch(search, 2, tiles[0]))
	if calls := m.net.count(tiles[0]); calls != 2 {
		t.Errorf("%d requests", calls)
	}
}

func TestSceneryPlaceSearchMoveKeeps(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search := m.open()
	near, ground := placeTestMaps(0, 1)[0], placeTestHeights(0, 2)
	metadata, kept, dropped := m.net.hold(placeTestMetadata), m.net.hold(placeTestKey(ground[0])), m.net.hold(placeTestKey(ground[1]))
	m.must(placeTestLook(search, 1))
	old := m.start(context.Background(), placeTestBatch(search, 1, near, ground[0], ground[1]))
	for _, hold := range []*placeTestHold{metadata, kept, dropped} {
		wstestutil.WaitSignal(t, "a request", hold.arrived)
	}
	m.must(placeTestLook(search, 2, near, ground[0]))
	m.wait("the batch of the old look", errPlaceStale, old)
	wstestutil.WaitSignal(t, "the end of the other tile", dropped.canceled)
	next := m.start(context.Background(), placeTestBatch(search, 2, near, ground[0]))
	m.until("the batch of the next look", func() bool { return len(m.searches[search].look.batches) == 1 })
	close(metadata.release)
	close(kept.release)
	if reply := m.wait("the next look", nil, next); len(reply.Batch) != 2 {
		t.Errorf("%d tiles", len(reply.Batch))
	}
	if calls := m.net.total(); calls != 4 {
		t.Errorf("%d requests for 3 tiles and the metadata", calls)
	}

	// Kept work that the sketch did without ends with it.
	idle := m.net.hold(placeTestKey(ground[1]))
	m.must(placeTestLook(search, 3))
	old = m.start(context.Background(), placeTestBatch(search, 3, ground[1]))
	wstestutil.WaitSignal(t, "a request", idle.arrived)
	m.must(placeTestLook(search, 4, ground[1]))
	m.wait("the batch of the old look", errPlaceStale, old)
	m.must(placeTestBatch(search, 4, near, ground[0]))
	m.must(placeCommand{Op: "batch", Search: search, Generation: 4, SketchDone: true})
	wstestutil.WaitSignal(t, "the end of the kept request", idle.canceled)
	m.quiet()
}

func TestSceneryPlaceSearchDisconnect(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	first, second, tiles := m.open(), m.open(), placeTestHeights(0, 2)
	shared, alone := m.net.hold(placeTestKey(tiles[0])), m.net.hold(placeTestKey(tiles[1]))
	m.must(placeTestLook(first, 1))
	m.must(placeTestLook(second, 1))
	ctx, disconnect := context.WithCancel(context.Background())
	defer disconnect()
	gone := m.start(ctx, placeTestBatch(first, 1, tiles...))
	wstestutil.WaitSignal(t, "a request", shared.arrived)
	wstestutil.WaitSignal(t, "a request", alone.arrived)
	stays := m.start(context.Background(), placeTestBatch(second, 1, tiles[0]))
	m.until("the other search", func() bool { return len(m.works[placeTestKey(tiles[0])].users) == 2 })
	m.refuse("closing at work", errPlaceOrder, placeCommand{Op: "close", Search: first})
	disconnect()
	m.wait("the disconnected batch", context.Canceled, gone)
	wstestutil.WaitSignal(t, "the end of the request nobody needs", alone.canceled)
	m.refuse("the look of the lost batch", errPlaceFailed, placeTestBatch(first, 1, tiles[0]))
	// The request also outlives the search that pays for it.
	m.must(placeCommand{Op: "abort", Search: first})
	close(shared.release)
	m.wait("the other search", nil, stays)
	if _, err := m.execute(ctx, placeTestBatch(second, 1, tiles[1])); !errors.Is(err, context.Canceled) {
		t.Errorf("a request that had ended gave %v", err)
	}
	if m.net.count(tiles...) != 2 {
		t.Errorf("%d requests", m.net.count(tiles...))
	}
}

func TestSceneryPlaceSearchDeadline(t *testing.T) {
	m := newPlaceTestSearches(t, nil)
	search := m.open()
	near, ground := placeTestMaps(0, 1)[0], placeTestHeights(0, 3)
	m.must(placeTestLook(search, 1))
	m.clock.Advance(12 * time.Second)
	m.must(placeTestBatch(search, 1, near, ground[0]))
	m.must(placeCommand{Op: "batch", Search: search, Generation: 1, SketchDone: true})
	m.clock.Advance(4 * time.Minute) // the user looks at the sketch
	m.must(placeCommand{Op: "settle", Search: search, Generation: 1})
	m.clock.Advance(7 * time.Second)
	m.must(placeTestBatch(search, 1, ground[1]))
	hold := m.net.hold(placeTestKey(ground[2]))
	slow := m.start(context.Background(), placeTestBatch(search, 1, ground[2]))
	wstestutil.WaitSignal(t, "the request", hold.arrived)
	m.clock.Advance(999 * time.Millisecond)
	select {
	case <-hold.canceled:
		t.Error("canceled before the deadline")
	default:
	}
	m.clock.Advance(time.Millisecond)
	m.wait("the slow batch", errPlaceLate, slow)
	wstestutil.WaitSignal(t, "its cancellation", hold.canceled)
	m.refuse("a batch after the deadline", errPlaceLate, placeTestBatch(search, 1, ground[1]))

	// Time spent on reading what is there does not prevent the save.
	m.settle(search, 2, near, ground[0])
	m.clock.Advance(time.Minute)
	m.refuse("a batch after the deadline", errPlaceLate, placeTestBatch(search, 2, ground[1]))
	m.must(placeTestConfirm(search, 2))
	m.must(placeTestLook(search, 3))
	m.must(placeTestBatch(search, 3, near, ground[0]))
	m.clock.Advance(20 * time.Second)
	m.refuse("a sketch after the deadline", errPlaceLate, placeCommand{Op: "batch", Search: search, Generation: 3, SketchDone: true})
}

func TestSceneryPlaceSearchIdle(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.HotEntries, l.LookSeconds = 1, 1000 })
	search, tiles := m.open(), placeTestHeights(0, 3)
	m.must(placeTestLook(search, 1))
	m.must(placeTestBatch(search, 1, tiles[0], tiles[1]))
	if files := m.files.files(t); len(files) != 1 {
		t.Errorf("%d staged tiles", len(files))
	}
	hold := m.net.hold(placeTestKey(tiles[2]))
	slow := m.start(context.Background(), placeTestBatch(search, 1, tiles[2]))
	wstestutil.WaitSignal(t, "the request", hold.arrived)
	m.clock.Advance(500 * time.Second) // work is no idleness
	close(hold.release)
	m.wait("the slow batch", nil, slow)
	for range 3 {
		m.clock.Advance(299 * time.Second)
		m.must(placeTestLook(search, m.clock.Now().Unix()))
	}
	m.mu.Lock()
	gone := m.searches[search].gone
	m.mu.Unlock()
	m.clock.Advance(300 * time.Second)
	m.refuse("an expired search", errPlaceGone, placeTestLook(search, m.clock.Now().Unix()))
	wstestutil.WaitSignal(t, "the cleanup", gone)
	m.quiet()
	if files := m.files.files(t); len(files) != 0 || len(m.tiles) != 0 {
		t.Errorf("%d files and %d tiles stay", len(files), len(m.tiles))
	}
	m.open()
	m.open()
}

// While a place is being written, whatever ends its look keeps it from being
// published, and leaves no file behind.
func TestSceneryPlaceSearchConfirmInterrupted(t *testing.T) {
	for name, test := range map[string]struct {
		act  func(m *placeTestSearches, search string, disconnect func()) <-chan placeTestResult
		want error
		ends bool
	}{
		"move": {func(m *placeTestSearches, search string, _ func()) <-chan placeTestResult {
			return m.start(context.Background(), placeTestLook(search, 2))
		}, errPlaceStale, false},
		"abort": {func(m *placeTestSearches, search string, _ func()) <-chan placeTestResult {
			return m.start(context.Background(), placeCommand{Op: "abort", Search: search})
		}, errPlaceGone, true},
		"disconnect": {func(_ *placeTestSearches, _ string, disconnect func()) <-chan placeTestResult {
			disconnect()
			return nil
		}, context.Canceled, false},
		"shutdown": {func(m *placeTestSearches, _ string, _ func()) <-chan placeTestResult {
			done := make(chan placeTestResult, 1)
			go func() {
				m.shutdown()
				done <- placeTestResult{}
			}()
			return done
		}, errPlaceClosed, true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newPlaceTestSearches(t, func(l *placeLimits) { l.HotEntries = 1 })
			search := m.open()
			m.settle(search, 1, append(placeTestMaps(0, 1), placeTestHeights(0, 2)...)...)
			m.quiet()
			ctx, disconnect := context.WithCancel(context.Background())
			defer disconnect()
			// Without a free slot the staged tiles cannot be read.
			for range cap(m.disk.slots) {
				m.disk.slots <- struct{}{}
			}
			m.mu.Lock()
			s := m.searches[search]
			look := s.look
			m.mu.Unlock()
			confirm := m.start(ctx, placeTestConfirm(search, 1))
			m.until("the save", func() bool { return look.step == placeConfirming })
			m.refuse("a second confirm", errPlaceOrder, placeTestConfirm(search, 1))
			m.refuse("a batch while saving", errPlaceOrder, placeTestBatch(search, 1, placeTestHeights(0, 1)...))
			acted := test.act(m, search, disconnect)
			m.until("the interruption", func() bool { return s.ended == test.ends && (s.ended || s.look != look || name == "disconnect") })
			for range cap(m.disk.slots) {
				<-m.disk.slots
			}
			m.wait("the confirm", test.want, confirm)
			if acted != nil {
				m.wait("the interruption", nil, acted)
			}
			if got := m.disk.catalog(); len(got) != 0 {
				t.Errorf("saved %+v", got)
			}
			for file := range m.files.files(t) {
				if test.ends || !strings.HasPrefix(file, search) {
					t.Errorf("%s stays", file)
				}
			}
			if name == "disconnect" {
				m.must(placeTestConfirm(search, 1)) // the look is still good
			}
		})
	}
}

// A tile that cannot be staged is reported, and never asked for again.
func TestSceneryPlaceSearchStagingFails(t *testing.T) {
	m := newPlaceTestSearches(t, func(l *placeLimits) { l.HotEntries = 1 })
	search, tiles := m.open(), append(placeTestMaps(0, 1), placeTestHeights(0, 1)...)
	blocker := filepath.Join(m.files.path, placeStageName(search, 0))
	if err := os.MkdirAll(filepath.Join(blocker, "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	m.settle(search, 1, tiles...)
	m.refuse("a place without one of its tiles", errPlaceLost, placeTestConfirm(search, 1))
	m.must(placeTestLook(search, 2))
	m.refuse("the lost tile", errPlaceLost, placeTestBatch(search, 2, tiles...))
	if calls := m.net.count(tiles...); calls != 2 {
		t.Errorf("%d requests for 2 tiles", calls)
	}
	// Its file could not be removed either. The next search to end does that.
	m.must(placeCommand{Op: "abort", Search: search})
	if len(m.leftover) != 1 {
		t.Errorf("%d searches with files left", len(m.leftover))
	}
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	m.must(placeCommand{Op: "close", Search: m.open()})
	if files := m.files.files(t); len(files) != 0 || len(m.leftover) != 0 {
		t.Errorf("%d files and %d searches left", len(files), len(m.leftover))
	}
}
