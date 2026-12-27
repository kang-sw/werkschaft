package wsdashboard

import (
	"cmp"
	"container/list"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
)

// placePool holds the running work and the received tiles of all searches.
type placePool struct {
	works  map[placeKey]*placeWork // what a new batch can still join
	queue  []*placeWork            // not sent yet, oldest first
	active int                     // requests sent whose bytes are not kept yet
	tiles  map[placeKey]*placeHeld
	hot    *list.List // of *placeHeld with bytes in memory, last used first
	bytes  int        // in hot
}

func newPlacePool() placePool {
	return placePool{works: map[placeKey]*placeWork{}, tiles: map[placeKey]*placeHeld{}, hot: list.New()}
}

// placeHeld is a received tile. It stays until the last search that used it
// ends. Between two calls that hold mu, its bytes are in memory or in the
// staging of every owner, unless err says that they are lost. A lost tile is
// not asked for again.
type placeHeld struct {
	key    placeKey
	record placeRecord
	owners map[*placeSearch]int // its number in the staging, or noPlaceNumber
	bytes  []byte
	hot    *list.Element
	err    error
}

const noPlaceNumber = -1

// placeWork is one request, or one read of a staged tile, that any number of
// batches wait for. It is canceled when none is left.
type placeWork struct {
	key    placeKey
	users  map[*placeBatch]bool
	ctx    context.Context
	cancel context.CancelFunc

	payer    *placeSearch // the one search whose budget it uses, once sent
	reserved int

	// Set once the bytes are here, or are coming from the disk. From then on
	// the work ends by itself.
	held *placeHeld
}

// placeBatch collects the payloads of a request of the page. The one in
// placeRun.keep has no tiles and only keeps work alive.
type placeBatch struct {
	look     *placeRun
	tiles    []placeTile
	payloads []placePayload
	left     int
	err      error
	ready    chan struct{}
}

func (b *placeBatch) running() bool { return b.look.batches[b] }

func (h *placeHeld) own(s *placeSearch) {
	if _, known := h.owners[s]; !known {
		h.owners[s] = noPlaceNumber
	}
}

// sorted returns the inputs of a look in an order that does not depend on the
// order of the replies, so that equal places have equal files.
func (look *placeRun) sorted() []*placeHeld {
	inputs := make([]*placeHeld, 0, len(look.inputs))
	for _, held := range look.inputs {
		inputs = append(inputs, held)
	}
	slices.SortFunc(inputs, func(a, b *placeHeld) int {
		s, t := a.key.Tile, b.key.Tile
		return cmp.Or(cmp.Compare(s.Service, t.Service), cmp.Compare(s.Z, t.Z), cmp.Compare(s.X, t.X), cmp.Compare(s.Y, t.Y))
	})
	return inputs
}

// The functions below need mu, except those that say otherwise.

func (s *placeSearch) key(tile placeTile) placeKey {
	if tile.Service == placeMapService {
		return placeKey{Tile: tile, Revision: s.revision}
	}
	return placeKey{Tile: tile}
}

// affordable reports whether the search can still send what these tiles need.
func (m *placeManager) affordable(s *placeSearch, tiles []placeTile) bool {
	fresh, metadata := 0, false
	for _, tile := range tiles {
		key := s.key(tile)
		if tile.Service == placeMapService && s.revision == "" {
			metadata = true
			fresh++
		} else if m.tiles[key] == nil && m.works[key] == nil {
			fresh++
		}
	}
	if metadata && m.works[placeKey{Metadata: true}] == nil {
		fresh++
	}
	if fresh == 0 {
		return true
	}
	for _, w := range m.queue {
		if w.serves(s) {
			fresh++
		}
	}
	return s.requests+fresh <= m.limits.Requests && s.wire < m.limits.WireBytes
}

func (w *placeWork) serves(s *placeSearch) bool {
	for b := range w.users {
		if b.look.search == s {
			return true
		}
	}
	return false
}

// request asks for all tiles of one service.
func (m *placeManager) request(b *placeBatch, service string) {
	for _, tile := range b.tiles {
		if tile.Service == service {
			m.want(b, b.look.search.key(tile))
		}
	}
}

// want gives the batch a tile at once, or lets it wait for the work on it.
func (m *placeManager) want(b *placeBatch, key placeKey) {
	if !b.running() {
		return
	}
	s, w, held := b.look.search, m.works[key], m.tiles[key]
	if held != nil {
		held.own(s)
	}
	switch {
	case w != nil:
		if w.held != nil {
			w.held.own(s)
		}
	case held == nil:
		w = &placeWork{key: key, users: map[*placeBatch]bool{}}
		w.ctx, w.cancel = context.WithCancel(context.Background())
		m.works[key], m.queue = w, append(m.queue, w)
	case held.err != nil:
		m.fail(b, held.err)
		return
	case held.hot != nil || held.record.Length == 0:
		m.deliver(b, held, held.bytes)
		return
	default:
		w = &placeWork{key: key, users: map[*placeBatch]bool{}, held: held, cancel: func() {}}
		m.works[key] = w
		for source, n := range held.owners {
			if n != noPlaceNumber {
				source.pins++
				m.tasks.Add(1)
				go m.load(w, source, n)
				break
			}
		}
	}
	w.users[b] = true
}

func (m *placeManager) deliver(b *placeBatch, held *placeHeld, bytes []byte) {
	i := slices.Index(b.tiles, held.key.Tile)
	if !b.running() || i < 0 {
		return
	}
	if held.hot != nil {
		m.hot.MoveToFront(held.hot)
	}
	b.payloads[i] = placePayload{Record: held.record, Bytes: bytes}
	b.look.inputs[held.key.Tile] = held
	if b.left--; b.left == 0 {
		m.finish(b, nil)
	}
}

// fail ends a batch that still runs, and with it the chance to confirm the look.
func (m *placeManager) fail(b *placeBatch, err error) {
	if b.running() {
		b.look.failed = true
		m.finish(b, err)
		m.release(b)
	}
}

func (m *placeManager) finish(b *placeBatch, err error) {
	b.err = err
	delete(b.look.batches, b)
	b.look.search.touched = m.clock.Now()
	close(b.ready)
}

// release cancels the work that only this batch waited for.
func (m *placeManager) release(b *placeBatch) {
	for key, w := range m.works {
		if !w.users[b] {
			continue
		}
		delete(w.users, b)
		if len(w.users) == 0 && w.held == nil {
			w.cancel()
			delete(m.works, key)
			m.queue = slices.DeleteFunc(m.queue, func(queued *placeWork) bool { return queued == w })
		}
	}
}

// carry lets the next look of a search take over work on the tiles it keeps.
func (m *placeManager) carry(from, to *placeRun, keep []placeTile) {
	needsMap := slices.ContainsFunc(keep, func(tile placeTile) bool { return tile.Service == placeMapService })
	for key, w := range m.works {
		if key.Metadata && !needsMap || !key.Metadata && !slices.Contains(keep, key.Tile) {
			continue
		}
		for b := range w.users {
			if b.look == from {
				w.users[to.keep] = true
				break
			}
		}
	}
}

// dispatch sends requests while slots are free.
func (m *placeManager) dispatch() {
	for i := 0; i < len(m.queue) && m.active < m.limits.Parallel; {
		w := m.queue[i]
		wait := m.charge(w)
		if w.payer == nil && wait {
			i++
			continue
		}
		m.queue = slices.Delete(m.queue, i, i+1)
		if w.payer == nil {
			w.cancel()
			m.complete(w, "", nil, errPlaceBudget)
			i = 0 // that may have changed the queue
			continue
		}
		m.active++
		m.tasks.Add(1)
		go m.send(w)
	}
}

// charge reserves the largest reply for a request in one search that waits for
// it. Without room for that, it says whether running requests may give some back.
func (m *placeManager) charge(w *placeWork) (wait bool) {
	most := m.replyLimit(w)
	for b := range w.users {
		s := b.look.search
		free := m.limits.WireBytes - s.wire - s.reserved
		if s.requests >= m.limits.Requests {
			continue
		}
		if free >= most || free > 0 && s.reserved == 0 {
			w.payer, w.reserved = s, min(free, most)
			s.requests++
			s.reserved += w.reserved
			return false
		}
		wait = wait || s.reserved > 0
	}
	return wait
}

func (m *placeManager) replyLimit(w *placeWork) int {
	if w.key.Metadata {
		return m.limits.MetadataBytes
	}
	return m.limits.TileBytes
}

// send runs without mu. It keeps its slot until the bytes are kept, which
// bounds the bytes in flight.
func (m *placeManager) send(w *placeWork) {
	defer m.tasks.Done()
	payload, wire, err := m.fetch(w.ctx, w.key, w.reserved)
	w.cancel()
	if err == nil && w.key.Metadata {
		if _, ok := placeRevisionDate(payload.Revision); !ok {
			err = errPlaceFetchBroken
		}
	}

	m.mu.Lock()
	w.payer.reserved -= w.reserved
	w.payer.wire += wire
	if errors.Is(err, errPlaceFetchTooLarge) && w.reserved < m.replyLimit(w) {
		err = errPlaceBudget
	} else if err != nil && placeErrorStatus(err) == http.StatusInternalServerError {
		err = &placeError{http.StatusBadGateway, "the service could not be reached", err}
	}
	if err == nil && !w.key.Metadata && len(w.users) > 0 {
		w.held = &placeHeld{key: w.key, record: payload.Record, owners: map[*placeSearch]int{}}
		for b := range w.users {
			w.held.own(b.look.search)
		}
		if len(payload.Bytes) > 0 {
			m.mu.Unlock()
			m.room.Lock()
			m.mu.Lock()
			m.makeRoom(len(payload.Bytes))
			m.put(w.held, payload.Bytes)
			m.room.Unlock()
		}
		err = w.held.err
		if len(w.held.owners) > 0 {
			m.tiles[w.key] = w.held
		}
	}
	m.active--
	m.complete(w, payload.Revision, payload.Bytes, err)
	m.dispatch()
	m.mu.Unlock()
}

// load runs without mu and brings a staged tile back into memory.
func (m *placeManager) load(w *placeWork, source *placeSearch, n int) {
	defer m.tasks.Done()
	m.room.Lock()
	defer m.room.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.makeRoom(w.held.record.Length)
	m.mu.Unlock()
	bytes, err := m.disk.load(source.id, n, w.held.record)
	m.mu.Lock()
	m.unpin(source)
	if err != nil {
		w.held.err = fmt.Errorf("%w: %w", errPlaceLost, err)
	} else {
		m.put(w.held, bytes)
	}
	m.complete(w, "", bytes, w.held.err)
}

// complete hands the result of a work to the batches that still wait for it.
func (m *placeManager) complete(w *placeWork, revision string, bytes []byte, err error) {
	if m.works[w.key] == w {
		delete(m.works, w.key)
	}
	users := w.users
	w.users = nil
	for b := range users {
		s := b.look.search
		if err == nil && w.key.Metadata && s.revision == "" {
			s.revision = revision
		}
	}
	for b := range users {
		switch {
		case b.ready == nil: // it only kept the work alive
		case err != nil:
			m.fail(b, err)
		case w.key.Metadata:
			m.request(b, placeMapService)
		default:
			m.deliver(b, w.held, bytes)
		}
	}
}

// read returns the bytes of an input of a place without making it hot. It runs
// without mu, for a search with a pin.
func (m *placeManager) read(s *placeSearch, held *placeHeld) ([]byte, error) {
	m.mu.Lock()
	bytes, n, err := held.bytes, noPlaceNumber, held.err
	if number, owned := held.owners[s]; owned {
		n = number
	}
	m.mu.Unlock()
	if bytes != nil || err != nil {
		return bytes, err
	}
	bytes, err = m.disk.load(s.id, n, held.record)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPlaceLost, err)
	}
	return bytes, nil
}

// disown takes an ended search off all tiles and drops those without an owner.
func (m *placeManager) disown(s *placeSearch) {
	for _, w := range m.works {
		if w.held != nil {
			delete(w.held.owners, s)
		}
	}
	for key, held := range m.tiles {
		if delete(held.owners, s); len(held.owners) == 0 {
			delete(m.tiles, key)
			m.cool(held)
		}
	}
}

func (m *placeManager) cool(held *placeHeld) {
	if held.hot != nil {
		m.hot.Remove(held.hot)
		m.bytes -= len(held.bytes)
		held.hot, held.bytes = nil, nil
	}
}

// makeRoom moves the tiles used longest ago to the disk until so many bytes
// fit in memory. It needs room as well, and lets go of mu while it writes.
func (m *placeManager) makeRoom(size int) {
	if size > m.limits.HotBytes {
		return
	}
	for m.bytes+size > m.limits.HotBytes || m.hot.Len() >= m.limits.HotEntries {
		oldest := m.hot.Back()
		if oldest == nil {
			return
		}
		held := oldest.Value.(*placeHeld)
		m.spill(held, held.bytes)
		m.cool(held)
	}
}

// put keeps the bytes in memory if they fit, or else on disk. It needs room as well.
func (m *placeManager) put(held *placeHeld, bytes []byte) {
	if len(held.owners) == 0 {
		return
	}
	if m.bytes+len(bytes) > m.limits.HotBytes || m.hot.Len() >= m.limits.HotEntries {
		m.spill(held, bytes)
		return
	}
	held.bytes, held.hot = bytes, m.hot.PushFront(held)
	m.bytes += len(bytes)
}

// spill stores a tile for every owner that has not stored it yet, also for
// those that join meanwhile. It lets go of mu while it writes.
func (m *placeManager) spill(held *placeHeld, bytes []byte) {
	for held.err == nil {
		var owner *placeSearch
		for s, n := range held.owners {
			if n == noPlaceNumber {
				owner = s
			}
		}
		if owner == nil {
			return
		}
		n := owner.staged
		owner.staged++
		owner.pins++
		m.mu.Unlock()
		err := m.disk.stage(owner.id, n, bytes)
		m.mu.Lock()
		if _, still := held.owners[owner]; still {
			held.owners[owner] = n
			if err != nil {
				held.err = fmt.Errorf("%w: %w", errPlaceLost, err)
			}
		}
		m.unpin(owner)
	}
}
