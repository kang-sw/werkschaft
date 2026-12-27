package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"sync"
	"time"
)

// placeCommand is one operation of the page. The HTTP side has checked which
// fields an operation has; the values are checked here.
type placeCommand struct {
	Op         string      `json:"op"`
	Search     string      `json:"search,omitempty"`
	Look       *placeLook  `json:"look,omitempty"`
	Keep       []placeTile `json:"keep,omitempty"`
	Generation int64       `json:"generation,omitempty"`
	Tiles      []placeTile `json:"tiles,omitempty"`
	SketchDone bool        `json:"sketchDone,omitempty"`
	View       *placeView  `json:"view,omitempty"`
	Settlement string      `json:"settlement,omitempty"`
	Version    int         `json:"version,omitempty"`
}

// The payloads of a batch are in the order of its tiles and must not be changed.
type placeReply struct {
	Search string         `json:"search,omitempty"`
	Entry  *placeEntry    `json:"entry,omitempty"`
	Batch  []placePayload `json:"-"`
}

// placeError is safe to show: its text holds nothing of a service or a path.
type placeError struct {
	status int
	text   string
	cause  error
}

func (e *placeError) Error() string { return e.text }
func (e *placeError) Unwrap() error { return e.cause }

var (
	errPlaceInput    = &placeError{status: http.StatusBadRequest, text: "the request has an invalid value"}
	errPlaceSearches = &placeError{status: http.StatusTooManyRequests, text: "too many searches are open"}
	errPlaceBatches  = &placeError{status: http.StatusTooManyRequests, text: "too many batches are running"}
	errPlaceRequests = &placeError{status: http.StatusTooManyRequests, text: "the look has no requests left"}
	errPlaceBudget   = &placeError{status: http.StatusTooManyRequests, text: "the search has no requests or bytes left"}
	errPlaceGone     = &placeError{status: http.StatusGone, text: "the search has ended"}
	errPlaceStale    = &placeError{status: http.StatusConflict, text: "a newer look has replaced this one"}
	errPlaceOrder    = &placeError{status: http.StatusConflict, text: "the search is not ready for this"}
	errPlaceFailed   = &placeError{status: http.StatusConflict, text: "a request of this look has failed"}
	errPlaceLate     = &placeError{status: http.StatusGatewayTimeout, text: "the look has no fetch time left"}
	errPlaceLost     = &placeError{status: http.StatusInsufficientStorage, text: "a received tile could not be kept"}
	errPlaceClosed   = &placeError{status: http.StatusServiceUnavailable, text: "the place search is closing"}
	errPlaceSize     = &placeError{status: http.StatusRequestEntityTooLarge, text: "the saved place is too large"}
)

// placeFailures gives the other errors a status and a safe text. The first
// match counts, and an unknown error matches none.
var placeFailures = []struct {
	cause  error
	status int
	text   string
}{
	{context.Canceled, http.StatusRequestTimeout, "the request was canceled"},
	{context.DeadlineExceeded, http.StatusGatewayTimeout, "the service took too long"},
	{errPlaceDiskFull, http.StatusInsufficientStorage, errPlaceDiskFull.Error()},
	{errPlaceDiskBusy, http.StatusServiceUnavailable, errPlaceDiskBusy.Error()},
	{errPlaceFetchRefused, http.StatusBadGateway, errPlaceFetchRefused.Error()},
	{errPlaceFetchTooLarge, http.StatusBadGateway, errPlaceFetchTooLarge.Error()},
	{errPlaceFetchBroken, http.StatusBadGateway, errPlaceFetchBroken.Error()},
	{errPlaceDamaged, http.StatusNotFound, "there is no such place"},
	{fs.ErrNotExist, http.StatusNotFound, "there is no such place"},
}

func placeFailure(err error) *placeError {
	var known *placeError
	if errors.As(err, &known) {
		return known
	}
	for _, failure := range placeFailures {
		if errors.Is(err, failure.cause) {
			return &placeError{failure.status, failure.text, err}
		}
	}
	return &placeError{http.StatusInternalServerError, "the place could not be handled", err}
}

// placeErrorStatus also covers the errors of the disk cache. Those of execute
// already have a safe text.
func placeErrorStatus(err error) int { return placeFailure(err).status }

type placeStep int

const (
	placeSketching  placeStep = iota // sketch tiles may be asked for
	placeSketched                    // the clock stands until the page settles
	placeSettled                     // the other tiles may be asked for
	placeConfirming                  // the place is being saved
	placeConfirmed
)

// placeSearch is one slot. Moves replace its look but keep its budget and tiles.
type placeSearch struct {
	id       string
	look     *placeRun
	revision string // of the map, from the first look that needed it

	requests, wire, reserved int // spent upstream, and bytes that running requests may still take

	touched time.Time
	idle    guideTimer

	staged int  // tiles numbered for staging so far
	pins   int  // users of its staging
	ended  bool // the slot stays taken until its staging is gone
	unused chan struct{}
	gone   chan struct{}
}

// placeRun is one look of a search, until the next one replaces it.
type placeRun struct {
	placeLook
	search   *placeSearch
	step     placeStep
	spent    int // lookups, also those that needed no request
	metadata bool
	failed   bool
	inputs   map[placeTile]*placeHeld
	batches  map[*placeBatch]bool
	keep     *placeBatch        // stands for work of the look before that this one may reuse
	cancel   context.CancelFunc // of a running confirm

	late  bool
	left  time.Duration // fetch time, not counting since
	since time.Time     // zero while the clock stands
	timer guideTimer
}

// placeManager coordinates all place searches of a daemon. It owns the disk
// cache. Only disk.catalog and disk.open may be used from outside, and the
// caller ends those before shutdown.
//
// Lock order: room, then mu, then the locks of the disk cache. The network and
// tile files are only used without mu.
type placeManager struct {
	disk   *placeDisk
	fetch  placeFetch
	limits placeLimits
	clock  guideClock

	room  sync.Mutex     // held by the one tile that is becoming hot
	tasks sync.WaitGroup // every goroutine
	stop  sync.Once

	mu       sync.Mutex
	closed   bool
	searches map[string]*placeSearch
	leftover map[string]bool // ended searches with files that could not be removed
	placePool
}

// newPlaceManager starts nothing. The manager closes the disk cache.
func newPlaceManager(disk *placeDisk, fetch placeFetch, limits placeLimits) *placeManager {
	return &placeManager{
		disk: disk, fetch: fetch, limits: limits, clock: realGuideClock{},
		searches: map[string]*placeSearch{}, leftover: map[string]bool{}, placePool: newPlacePool(),
	}
}

// shutdown ends all searches, waits for their work and closes the disk cache.
func (m *placeManager) shutdown() {
	m.stop.Do(func() {
		m.mu.Lock()
		m.closed = true
		for _, s := range m.searches {
			if !s.ended {
				m.end(s, errPlaceClosed)
			}
		}
		m.mu.Unlock()
		m.tasks.Wait()
		_ = m.disk.close()
	})
}

// execute runs one operation. The context is that of the request: its end
// cancels a batch or a confirm, but not work that others wait for.
func (m *placeManager) execute(ctx context.Context, cmd placeCommand) (placeReply, error) {
	reply, err := m.run(ctx, cmd)
	if err != nil {
		return placeReply{}, placeFailure(err)
	}
	return reply, nil
}

func (m *placeManager) run(ctx context.Context, cmd placeCommand) (placeReply, error) {
	if err := ctx.Err(); err != nil {
		return placeReply{}, err
	}
	if !m.validPlaceCommand(cmd) {
		return placeReply{}, errPlaceInput
	}
	if cmd.Op == "open" {
		id, err := m.open()
		return placeReply{Search: id}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return placeReply{}, errPlaceClosed
	}
	s := m.searches[cmd.Search]
	if s == nil || s.ended {
		return placeReply{}, errPlaceGone
	}
	s.touched = m.clock.Now()
	switch cmd.Op {
	case "look":
		return placeReply{}, m.look(s, *cmd.Look, cmd.Keep)
	case "abort", "close":
		if cmd.Op == "close" && s.busy() {
			return placeReply{}, errPlaceOrder
		}
		m.end(s, errPlaceGone)
		m.mu.Unlock()
		defer m.mu.Lock()
		select {
		case <-s.gone:
			return placeReply{}, nil
		case <-ctx.Done():
			return placeReply{}, ctx.Err()
		}
	}
	look := s.look
	if look == nil {
		return placeReply{}, errPlaceOrder
	}
	if cmd.Generation != look.Generation {
		return placeReply{}, errPlaceStale
	}
	if look.failed && look.late {
		return placeReply{}, errPlaceLate
	}
	if look.failed {
		return placeReply{}, errPlaceFailed
	}
	switch {
	case cmd.Op == "settle":
		return placeReply{}, m.settle(look)
	case cmd.Op == "confirm":
		entry, err := m.confirm(ctx, look, cmd)
		return placeReply{Entry: entry}, err
	case cmd.SketchDone:
		return placeReply{}, m.sketched(look)
	}
	batch, err := m.batch(ctx, look, cmd.Tiles)
	return placeReply{Batch: batch}, err
}

func (m *placeManager) open() (string, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return "", errPlaceClosed
	}
	if len(m.searches) >= m.limits.Searches {
		return "", errPlaceSearches
	}
	s := &placeSearch{id: hex.EncodeToString(random[:]), touched: m.clock.Now(), unused: make(chan struct{}), gone: make(chan struct{})}
	m.searches[s.id] = s
	m.watch(s, m.idleTime())
	return s.id, nil
}

// The functions below need mu.

func (m *placeManager) idleTime() time.Duration {
	return time.Duration(m.limits.IdleSeconds) * time.Second
}

func (s *placeSearch) busy() bool {
	return s.look != nil && (len(s.look.batches) > 0 || s.look.step == placeConfirming)
}

// watch ends the search once it has had neither work nor input for long
// enough. A search has one such timer, which use does not touch.
func (m *placeManager) watch(s *placeSearch, wait time.Duration) {
	s.idle = m.clock.AfterFunc(wait, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s.ended {
			return
		}
		left := m.idleTime()
		if !s.busy() {
			left -= m.clock.Now().Sub(s.touched)
		}
		if left > 0 {
			m.watch(s, left)
			return
		}
		m.end(s, errPlaceGone)
	})
}

// end stops everything of a search. Its slot becomes free when nobody uses its
// staging any more and the staging is gone.
func (m *placeManager) end(s *placeSearch, reason error) {
	s.ended = true
	s.idle.Stop()
	if s.look != nil {
		m.leave(s.look, reason)
	}
	m.disown(s)
	if s.pins == 0 {
		close(s.unused)
	}
	m.tasks.Add(1)
	go func() {
		defer m.tasks.Done()
		defer close(s.gone)
		<-s.unused
		m.mu.Lock()
		m.leftover[s.id] = true
		ids := make([]string, 0, len(m.leftover))
		for id := range m.leftover {
			ids = append(ids, id)
		}
		m.mu.Unlock()
		for _, id := range ids {
			// What cannot be removed still counts on disk. The next search to
			// end tries again, and so does the next start.
			if m.disk.discard(id) == nil {
				m.mu.Lock()
				delete(m.leftover, id)
				m.mu.Unlock()
			}
		}
		m.mu.Lock()
		delete(m.searches, s.id)
		m.mu.Unlock()
	}()
}

func (m *placeManager) unpin(s *placeSearch) {
	if s.pins--; s.ended && s.pins == 0 {
		close(s.unused)
	}
}

func (m *placeManager) look(s *placeSearch, input placeLook, keep []placeTile) error {
	if s.look != nil && input.Generation <= s.look.Generation {
		return errPlaceStale
	}
	if input.View != nil {
		view := *input.View
		input.View = &view
	}
	old := s.look
	look := &placeRun{
		placeLook: input, search: s, inputs: map[placeTile]*placeHeld{}, batches: map[*placeBatch]bool{},
		left: time.Duration(m.limits.LookSeconds) * time.Second,
	}
	look.keep = &placeBatch{look: look}
	s.look = look
	if old != nil {
		m.carry(old, look, keep)
		m.leave(old, errPlaceStale)
	}
	m.startClock(look)
	return nil
}

// leave ends a look. Work that nobody else waits for is canceled.
func (m *placeManager) leave(look *placeRun, reason error) {
	m.stopClock(look)
	if look.cancel != nil {
		look.cancel()
	}
	m.quit(look, reason)
}

// quit ends the batches of a look.
func (m *placeManager) quit(look *placeRun, reason error) {
	for b := range look.batches {
		m.fail(b, reason)
	}
	m.release(look.keep)
}

func (m *placeManager) startClock(look *placeRun) {
	look.since = m.clock.Now()
	look.timer = m.clock.AfterFunc(look.left, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		// A stopped timer can still get here, also after the clock went on.
		if look == look.search.look && !look.search.ended && m.isLate(look) {
			m.quit(look, errPlaceLate)
		}
	})
}

func (m *placeManager) stopClock(look *placeRun) {
	if look.since.IsZero() {
		return
	}
	look.timer.Stop()
	look.left -= m.clock.Now().Sub(look.since)
	look.since = time.Time{}
}

func (m *placeManager) isLate(look *placeRun) bool {
	if !look.since.IsZero() && m.clock.Now().Sub(look.since) >= look.left {
		look.late = true
	}
	return look.late
}

// batch returns the tiles of a look. It lets go of mu while it waits.
func (m *placeManager) batch(ctx context.Context, look *placeRun, tiles []placeTile) ([]placePayload, error) {
	most := m.limits.LookRequests
	switch look.step {
	case placeSketching:
		most = m.limits.SketchRequests
	case placeSettled:
	default:
		return nil, errPlaceOrder
	}
	cost, needsMap := len(tiles), false
	for _, tile := range tiles {
		needsMap = needsMap || tile.Service == placeMapService
	}
	if needsMap && !look.metadata {
		cost++ // the reader counts it in every look, although a search asks once
	}
	switch {
	case m.isLate(look):
		return nil, errPlaceLate
	case len(look.batches) >= m.limits.Parallel:
		return nil, errPlaceBatches
	case look.spent+cost > most:
		return nil, errPlaceRequests
	case !m.affordable(look.search, tiles):
		return nil, errPlaceBudget
	}
	look.spent += cost
	look.metadata = look.metadata || needsMap

	b := &placeBatch{look: look, tiles: tiles, payloads: make([]placePayload, len(tiles)), left: len(tiles), ready: make(chan struct{})}
	look.batches[b] = true
	m.request(b, placeHeightService)
	if look.search.revision != "" {
		m.request(b, placeMapService)
	} else if needsMap {
		m.want(b, placeKey{Metadata: true})
	}
	m.dispatch()

	m.mu.Unlock()
	select {
	case <-b.ready:
	case <-ctx.Done():
	}
	m.mu.Lock()
	m.fail(b, ctx.Err()) // no effect once the batch is ready
	if b.err != nil {
		return nil, b.err
	}
	return b.payloads, nil
}

// sketched stops the clock until settle.
func (m *placeManager) sketched(look *placeRun) error {
	if look.step != placeSketching || len(look.batches) > 0 || !look.complete() {
		return errPlaceOrder
	}
	if m.isLate(look) {
		return errPlaceLate
	}
	m.release(look.keep) // the sketch is there, so nothing kept for it is needed
	m.stopClock(look)
	look.step = placeSketched
	return nil
}

func (m *placeManager) settle(look *placeRun) error {
	if look.step != placeSketched {
		return errPlaceOrder
	}
	look.step = placeSettled
	m.startClock(look)
	return nil
}

// complete reports whether the look has a map tile and a height tile.
func (look *placeRun) complete() bool {
	seen := map[string]bool{}
	for tile, held := range look.inputs {
		seen[tile.Service] = seen[tile.Service] || !held.record.Missing
	}
	return seen[placeMapService] && seen[placeHeightService]
}

// confirm saves the place that the page has read and checked. It lets go of mu
// while it writes, and the gate looks again whether the look still stands. The
// fetch time does not apply, because nothing is fetched any more.
func (m *placeManager) confirm(ctx context.Context, look *placeRun, cmd placeCommand) (*placeEntry, error) {
	if look.step != placeSettled || len(look.batches) > 0 || !look.complete() {
		return nil, errPlaceOrder
	}
	if view := look.View; view != nil && *view != *cmd.View || view == nil && look.Point != cmd.View.Eye {
		return nil, errPlaceInput
	}
	entry := placeEntry{
		ID: placeID(cmd.View.Eye), Point: look.Point, View: *cmd.View,
		Completed: m.clock.Now().UTC().Format(placeTimeLayout), Settlement: cmd.Settlement,
	}
	saved, inputs := look.placeLook, look.sorted()
	header := placeHeader{
		Version: cmd.Version, Look: &saved, Entry: &entry,
		Credits: []string{placeTable.Map.Credit, placeTable.Height.Credit},
	}
	size := 0
	for _, held := range inputs {
		header.Records = append(header.Records, held.record)
		size += held.record.Length
	}
	// The page reads no larger place. A search can hold more than it has
	// fetched, because tiles that others fetched cost it nothing.
	if size > m.limits.WireBytes {
		return nil, errPlaceSize
	}

	s := look.search
	ctx, look.cancel = context.WithCancel(ctx)
	defer look.cancel()
	look.step = placeConfirming
	s.pins++
	m.mu.Unlock()
	err := m.disk.publish(ctx, header, func(i int) ([]byte, error) { return m.read(s, inputs[i]) }, func(commit func() error) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if look != s.look || s.ended {
			return errPlaceGate
		}
		if err := commit(); err != nil {
			return err
		}
		m.stopClock(look)
		look.step = placeConfirmed
		// An unchanged place keeps its older completion time. Every commit
		// needs mu, so no other place of this eye can have come in between.
		for _, there := range m.disk.catalog() {
			if there.ID == entry.ID {
				entry = there
			}
		}
		return nil
	})
	m.mu.Lock()
	m.unpin(s)
	s.touched = m.clock.Now()
	if err == nil {
		return &entry, nil
	}
	switch {
	case m.closed:
		return nil, errPlaceClosed
	case s.ended:
		return nil, errPlaceGone
	case look != s.look:
		return nil, errPlaceStale
	}
	look.step = placeSettled
	return nil, err
}
