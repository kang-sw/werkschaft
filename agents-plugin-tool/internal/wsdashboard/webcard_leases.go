package wsdashboard

import (
	"container/heap"
	"errors"
	"net"
	"strconv"
	"time"
)

// These bounds include dormant entries and crashed instances, not just sockets.
// Expiry uses a heap so beats do not rescan the instance collection.
const (
	webRegistryCap   = 256
	webInstanceCap   = 256
	webInstanceIDMax = 128
)

var (
	errWebOriginChanged = errors.New("the web card listener origin changed")
	errWebRegistryCap   = errors.New("the web card registry is full; inactive registrations must expire before opening another target")
)

type webRegistrationContext struct {
	instance, viewerHost string
	response             *webRegistration
}

type webLease struct {
	id, viewerHost, origin string
	beat                   time.Time
	index                  int
}

type webLeaseHeap []*webLease

func (h webLeaseHeap) Len() int           { return len(h) }
func (h webLeaseHeap) Less(i, j int) bool { return h[i].beat.Before(h[j].beat) }
func (h webLeaseHeap) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].index, h[j].index = i, j
}
func (h *webLeaseHeap) Push(v any) {
	l := v.(*webLease)
	l.index = len(*h)
	*h = append(*h, l)
}
func (h *webLeaseHeap) Pop() any {
	old := *h
	l := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	l.index = -1
	return l
}

func validWebInstanceID(id string) bool {
	if len(id) == 0 || len(id) > webInstanceIDMax {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func webEntryOrigin(e *webEntry, viewerHost string, port int) string {
	return "http://" + net.JoinHostPort(e.originHost(viewerHost), strconv.Itoa(port))
}

// finishRegistration ensures the listener and acquires the instance under the
// same lock used by last-release teardown. Registration alone is not an ID-less
// heartbeat. The optional context preserves the existing internal legacy API.
func (g *webRegistry) finishRegistration(e *webEntry, created bool, contexts []webRegistrationContext) error {
	var c webRegistrationContext
	if len(contexts) > 0 {
		c = contexts[0]
	}
	now := g.now()
	g.pruneLeases(e, now)
	if c.instance != "" && (!validWebInstanceID(c.instance) || (e.leases[c.instance] == nil && len(e.leases) >= webInstanceCap)) {
		if created {
			g.forget(e)
		}
		return &webRefusal{"too many card instances or invalid card_instance_id"}
	}
	port, err := g.ensure(e)
	if err != nil {
		if created {
			g.forget(e)
		}
		return err
	}
	e.activity = now
	if c.viewerHost == "" {
		return nil
	}
	origin := webEntryOrigin(e, c.viewerHost, port)
	if c.response != nil {
		c.response.OriginHost, c.response.Origin = e.originHost(c.viewerHost), origin
	}
	if c.instance == "" {
		if e.legacyOrigins == nil {
			e.legacyOrigins = map[string]time.Time{}
		}
		e.legacyOrigins[origin] = now
		return nil
	}
	e.managed = true
	if e.leases == nil {
		e.leases = map[string]*webLease{}
		e.origins = map[string]int{}
	}
	l := e.leases[c.instance]
	if l == nil {
		l = &webLease{id: c.instance}
		e.leases[l.id] = l
		l.beat = now
		heap.Push(&e.expiry, l)
	} else {
		g.dropOrigin(e, l.origin)
		l.beat = now
		heap.Fix(&e.expiry, l.index)
	}
	l.viewerHost, l.origin = c.viewerHost, origin
	e.origins[origin]++
	return nil
}

func (g *webRegistry) dropOrigin(e *webEntry, origin string) {
	if e.origins[origin] <= 1 {
		delete(e.origins, origin)
	} else {
		e.origins[origin]--
	}
}

func (g *webRegistry) pruneLeases(e *webEntry, now time.Time) {
	for len(e.expiry) > 0 && now.Sub(e.expiry[0].beat) >= g.live {
		l := heap.Pop(&e.expiry).(*webLease)
		delete(e.leases, l.id)
		g.dropOrigin(e, l.origin)
	}
	// Only the three canonical viewer hosts can register legacy origins.
	// Rebinding replaces their old origins below; this map stays bounded.
	for origin, stamp := range e.legacyOrigins {
		if now.Sub(stamp) >= g.live {
			delete(e.legacyOrigins, origin)
		}
	}
}

func (g *webRegistry) legacyLive(e *webEntry, now time.Time) bool {
	return !e.beat.IsZero() && now.Sub(e.beat) < g.live
}

func (g *webRegistry) releaseEntry(e *webEntry) {
	g.forget(e)
	if e.ln != nil {
		g.closeListener(e.ln)
	}
}

// frameForInstance never acquires or refreshes an instance lease. In particular,
// an expired wrapper cannot resurrect itself or create an ID-less heartbeat.
func (g *webRegistry) frameForInstance(id, instance, viewerHost string) (*webEntry, int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.byID[id]
	if e == nil {
		return nil, 0, nil
	}
	if g.closed {
		return e, 0, errWebClosed
	}
	now := g.now()
	g.pruneLeases(e, now)
	if instance != "" {
		l := e.leases[instance]
		if l == nil || l.viewerHost != viewerHost {
			return nil, 0, nil
		}
	} else {
		e.beat = now
	}
	e.activity = now
	port, err := g.ensure(e)
	if err == nil && instance == "" {
		g.refreshLegacyOrigin(e, viewerHost, now)
	}
	if err == nil && instance != "" && e.leases[instance].origin != webEntryOrigin(e, viewerHost, port) {
		return e, port, errWebOriginChanged
	}
	return e, port, err
}

func (g *webRegistry) refreshLegacyOrigin(e *webEntry, viewerHost string, now time.Time) {
	if viewerHost == "" || e.ln == nil {
		return
	}
	origin := webEntryOrigin(e, viewerHost, e.ln.port)
	// A load or beat cannot register a previously unregistered host.
	if _, ok := e.legacyOrigins[origin]; ok {
		e.legacyOrigins[origin] = now
	}
}

func (g *webRegistry) beatInstance(id, instance, viewerHost string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.byID[id]
	if g.closed || e == nil {
		return false
	}
	now := g.now()
	g.pruneLeases(e, now)
	if instance == "" {
		e.beat = now
		g.refreshLegacyOrigin(e, viewerHost, now)
	} else {
		l := e.leases[instance]
		if l == nil || l.viewerHost != viewerHost {
			return false
		}
		l.beat = now
		heap.Fix(&e.expiry, l.index)
	}
	e.activity = now
	return true
}

// unregisterInstance releases exactly one still-live static instance. A stale
// or unknown ID cannot trigger teardown or change legacy activity.
func (g *webRegistry) unregisterInstance(id, instance, viewerHost string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.byID[id]
	if g.closed || e == nil || e.target != nil || !validWebInstanceID(instance) {
		return false
	}
	now := g.now()
	g.pruneLeases(e, now)
	l := e.leases[instance]
	if l == nil || l.viewerHost != viewerHost {
		return false
	}
	heap.Remove(&e.expiry, l.index)
	delete(e.leases, l.id)
	g.dropOrigin(e, l.origin)
	if len(e.leases) == 0 && !g.legacyLive(e, now) {
		g.releaseEntry(e)
	}
	return true
}
