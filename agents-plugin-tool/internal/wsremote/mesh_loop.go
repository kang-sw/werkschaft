package wsremote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	meshLoopRepeatLimit    = 3
	meshLoopWindow         = 60 * time.Second
	meshLoopAlternateLimit = 20
	meshBreakerOpen        = 10 * time.Minute
)

type MeshEndpoint struct{ HostID, SessionID string }
type MeshEdge struct{ Src, Dst MeshEndpoint }
type LoopVerdict struct {
	Refused bool
	Tripped bool
	Until   time.Time
}
type MeshOpenBreaker struct {
	PairID string
	Edge   MeshEdge
	Until  time.Time
}
type meshObservation struct {
	at   time.Time
	edge MeshEdge
	hash [32]byte
}
type meshLoopPair struct {
	edge         MeshEdge
	observations []meshObservation
	until        time.Time
}

// MeshLoopDetector observes logical mail only; transport retries must not Record.
type MeshLoopDetector struct {
	mu    sync.Mutex
	now   func() time.Time
	pairs map[string]*meshLoopPair
}

func NewMeshLoopDetector(now func() time.Time) *MeshLoopDetector {
	if now == nil {
		now = time.Now
	}
	return &MeshLoopDetector{now: now, pairs: map[string]*meshLoopPair{}}
}

func MeshPairID(edge MeshEdge) string {
	a, b := edge.Src, edge.Dst
	if a.HostID > b.HostID || (a.HostID == b.HostID && a.SessionID > b.SessionID) {
		a, b = b, a
	}
	wire, _ := json.Marshal([2]MeshEndpoint{a, b})
	sum := sha256.Sum256(wire)
	return hex.EncodeToString(sum[:])
}

func meshTextHash(text string) [32]byte {
	normalized := cases.Fold().String(norm.NFC.String(text))
	return sha256.Sum256([]byte(strings.Join(strings.Fields(normalized), " ")))
}

func meshLoopCheck(pair *meshLoopPair, edge MeshEdge, hash [32]byte, now time.Time) LoopVerdict {
	if pair == nil {
		return LoopVerdict{}
	}
	if now.Before(pair.until) {
		return LoopVerdict{Refused: true, Until: pair.until}
	}
	cutoff := now.Add(-meshLoopWindow)
	repeats, alternating := 1, 1
	last := edge
	run := true
	for i := len(pair.observations) - 1; i >= 0; i-- {
		observation := pair.observations[i]
		if !observation.at.After(cutoff) {
			break
		}
		if observation.edge == edge && observation.hash == hash {
			repeats++
		}
		if run {
			if observation.edge.Src == last.Dst && observation.edge.Dst == last.Src {
				alternating++
				last = observation.edge
			} else {
				run = false
			}
		}
	}
	if repeats >= meshLoopRepeatLimit || alternating > meshLoopAlternateLimit {
		return LoopVerdict{Refused: true, Tripped: true, Until: now.Add(meshBreakerOpen)}
	}
	return LoopVerdict{}
}

// Check neither adds observations nor installs the breaker it predicts.
func (d *MeshLoopDetector) Check(edge MeshEdge, text string) LoopVerdict {
	d.mu.Lock()
	defer d.mu.Unlock()
	return meshLoopCheck(d.pairs[MeshPairID(edge)], edge, meshTextHash(text), d.now())
}

func (d *MeshLoopDetector) prune(now time.Time) {
	cutoff := now.Add(-meshLoopWindow)
	for id, pair := range d.pairs {
		n := 0
		for n < len(pair.observations) && !pair.observations[n].at.After(cutoff) {
			n++
		}
		if n > 0 {
			pair.observations = append([]meshObservation(nil), pair.observations[n:]...)
		}
		if !now.Before(pair.until) {
			pair.until = time.Time{}
			if len(pair.observations) == 0 {
				delete(d.pairs, id)
			}
		}
	}
}

// Record returns the same refusal as Check and installs a predicted breaker.
// Mail refused by an already-open breaker does not extend its lifetime.
func (d *MeshLoopDetector) Record(edge MeshEdge, text string) LoopVerdict {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.prune(now)
	id, hash := MeshPairID(edge), meshTextHash(text)
	pair := d.pairs[id]
	verdict := meshLoopCheck(pair, edge, hash, now)
	if verdict.Refused && !verdict.Tripped {
		return verdict
	}
	if pair == nil {
		pair = &meshLoopPair{edge: edge}
		d.pairs[id] = pair
	}
	pair.observations = append(pair.observations, meshObservation{now, edge, hash})
	if verdict.Tripped {
		pair.until = verdict.Until
	}
	return verdict
}

// InstallPeerBreaker reports a newly opened pair; existing breakers are unchanged.
func (d *MeshLoopDetector) InstallPeerBreaker(edge MeshEdge, until time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	d.prune(now)
	id := MeshPairID(edge)
	if pair := d.pairs[id]; pair != nil && now.Before(pair.until) {
		return false
	}
	if cap := now.Add(meshBreakerOpen); until.After(cap) {
		until = cap
	}
	if !until.After(now) {
		return false
	}
	pair := d.pairs[id]
	if pair == nil {
		pair = &meshLoopPair{edge: edge}
		d.pairs[id] = pair
	}
	pair.until = until
	return true
}

func (d *MeshLoopDetector) Reset(pairID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.pairs, pairID)
}
func (d *MeshLoopDetector) ResetAll() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pairs = map[string]*meshLoopPair{}
}
func (d *MeshLoopDetector) OpenBreakers() []MeshOpenBreaker {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	out := []MeshOpenBreaker{}
	for id, pair := range d.pairs {
		if now.Before(pair.until) {
			out = append(out, MeshOpenBreaker{id, pair.edge, pair.until})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PairID < out[j].PairID })
	return out
}
