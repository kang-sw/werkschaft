// Package wslockview projects controller records into a transient display view.
package wslockview

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
)

type WakeMeta struct {
	Domain  string          `json:"domain"`
	Lane    string          `json:"lane"`
	Event   string          `json:"event"`
	PID     int             `json:"pid,omitempty"`
	ETA     string          `json:"eta,omitempty"`
	Profile string          `json:"profile,omitempty"`
	Notice  string          `json:"notice,omitempty"`
	Remote  json.RawMessage `json:"remote,omitempty"`
}
type Attempt struct {
	wslock.Attempt
	Domain   string          `json:"domain"`
	ExecID   string          `json:"exec_id,omitempty"`
	Owner    string          `json:"owner"`
	Lane     string          `json:"lane"`
	Profile  string          `json:"profile,omitempty"`
	ETA      string          `json:"eta,omitempty"`
	Notice   string          `json:"notice,omitempty"`
	External bool            `json:"external"`
	Remote   json.RawMessage `json:"remote,omitempty"`
}
type Lane struct {
	Name    string    `json:"name"`
	Holders []Attempt `json:"holders"`
	Waiters []Attempt `json:"waiters"`
}
type State struct {
	Revision uint64 `json:"revision"`
	Lanes    []Lane `json:"lanes"`
}
type observer interface {
	Snapshot(context.Context) (wslock.Snapshot, error)
	ReapIfDead(context.Context, string) (bool, error)
	Close() error
}
type Projector struct {
	mu        sync.Mutex
	root      string
	directory *os.File
	lanes     map[string]observer
	own       map[string]execjob.LockMeta
	wakes     map[string]WakeMeta
	state     State
	closed    bool
	lastErr   error
}

var _ execjob.LockProjector = (*Projector)(nil)

func New(root string) (*Projector, error) {
	var err error
	if root == "" {
		root, err = wslock.Root()
		if err != nil {
			return nil, err
		}
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	return &Projector{root: root, directory: dir, lanes: make(map[string]observer), own: make(map[string]execjob.LockMeta), wakes: make(map[string]WakeMeta), state: State{Lanes: []Lane{}}}, nil
}
func (p *Projector) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	var err error
	for _, l := range p.lanes {
		err = errors.Join(err, l.Close())
	}
	return errors.Join(err, p.directory.Close())
}
func (p *Projector) Track(domain string, meta execjob.LockMeta) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	lane, err := wslock.NormalizeLane(meta.Lane)
	if err != nil {
		p.lastErr = err
		return
	}
	meta.Lane = lane
	p.own[domain] = meta
	p.lastErr = p.refresh()
}

// Untrack never fences a live or uncertain domain. ReapIfDead owns that proof.
func (p *Projector) Untrack(domain string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	var err error
	// Discover lanes first, including records from a reattached controller.
	err = p.refresh()
	for _, l := range p.lanes {
		_, e := l.ReapIfDead(context.Background(), domain)
		err = errors.Join(err, e)
	}
	delete(p.own, domain)
	delete(p.wakes, domain)
	p.lastErr = errors.Join(err, p.refresh())
}
func (p *Projector) Wake(meta WakeMeta) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return os.ErrClosed
	}
	lane, err := wslock.NormalizeLane(meta.Lane)
	if err != nil {
		return err
	}
	meta.Lane = lane
	meta.Remote = append(json.RawMessage(nil), meta.Remote...)
	p.wakes[meta.Domain] = meta
	p.lastErr = p.refresh()
	return p.lastErr
}
func (p *Projector) Refresh() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastErr = p.refresh()
	return p.lastErr
}
func (p *Projector) State() (State, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastErr = p.refresh()
	return clone(p.state), p.lastErr
}
func clone(s State) State {
	result := State{Revision: s.Revision, Lanes: make([]Lane, len(s.Lanes))}
	for i, l := range s.Lanes {
		result.Lanes[i] = Lane{Name: l.Name, Holders: append([]Attempt{}, l.Holders...), Waiters: append([]Attempt{}, l.Waiters...)}
		for j := range result.Lanes[i].Holders {
			a := &result.Lanes[i].Holders[j]
			a.Remote = append(json.RawMessage(nil), a.Remote...)
		}
		for j := range result.Lanes[i].Waiters {
			a := &result.Lanes[i].Waiters[j]
			a.Remote = append(json.RawMessage(nil), a.Remote...)
		}
	}
	return result
}
func (p *Projector) Status(lane, domain string) (string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastErr = p.refresh()
	lane, err := wslock.NormalizeLane(lane)
	if err != nil {
		return "", 0
	}
	for _, l := range p.state.Lanes {
		if l.Name != lane {
			continue
		}
		for _, a := range l.Holders {
			if a.Domain == domain {
				return "running", 0
			}
		}
		for _, a := range l.Waiters {
			if a.Domain == domain {
				return "queued", a.Position
			}
		}
	}
	return "", 0
}
func (p *Projector) Counts() (n, k, q int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, l := range p.state.Lanes {
		live := false
		held := false
		for _, a := range l.Holders {
			if a.Liveness != wslock.Dead {
				held = true
			}
			if a.Liveness == wslock.Alive {
				live = true
			}
		}
		for _, a := range l.Waiters {
			if a.Liveness != wslock.Dead {
				q++
			}
			if a.Liveness == wslock.Alive {
				live = true
			}
		}
		if held {
			n++
		}
		if live {
			k++
		}
	}
	return
}
func (p *Projector) Revision() uint64 { p.mu.Lock(); defer p.mu.Unlock(); return p.state.Revision }

func (p *Projector) refresh() error {
	if p.closed {
		return os.ErrClosed
	}
	if _, err := p.directory.Seek(0, 0); err != nil {
		return err
	}
	entries, err := p.directory.ReadDir(-1)
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if e.IsDir() && wslock.ValidateLane(e.Name()) == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	next := State{Lanes: []Lane{}}
	seen := make(map[string]bool)
	for _, name := range names {
		l := p.lanes[name]
		if l == nil {
			l, err = wslock.New(filepath.Join(p.root, name), wslock.Options{})
			if err != nil {
				return err
			}
			p.lanes[name] = l
		}
		snap, e := l.Snapshot(context.Background())
		if e != nil {
			return e
		}
		lane := Lane{Name: name, Holders: []Attempt{}, Waiters: []Attempt{}}
		for _, raw := range snap.Attempts {
			seen[raw.ID] = true
			a := Attempt{Attempt: raw, Domain: raw.ID, Lane: name, Owner: "unknown external", External: true}
			if m, ok := p.wakes[raw.ID]; ok {
				a.Profile = m.Profile
				a.ETA = m.ETA
				a.Notice = m.Notice
				a.Remote = append(json.RawMessage(nil), m.Remote...)
			}
			if m, ok := p.own[raw.ID]; ok {
				a.ExecID = m.ExecID
				a.Owner = m.Owner
				a.External = false
				if m.Profile != "" {
					a.Profile = m.Profile
				}
				if m.ETA != "" {
					a.ETA = m.ETA
				}
				if m.Notice != "" {
					a.Notice = m.Notice
				}
			}
			if raw.Phase == "held" {
				lane.Holders = append(lane.Holders, a)
			} else if raw.Phase == "waiting" {
				lane.Waiters = append(lane.Waiters, a)
			}
		}
		if len(lane.Holders)+len(lane.Waiters) > 0 {
			next.Lanes = append(next.Lanes, lane)
		}
	}
	for domain := range p.wakes {
		if !seen[domain] {
			delete(p.wakes, domain)
		}
	}
	if !reflect.DeepEqual(next.Lanes, p.state.Lanes) {
		next.Revision = p.state.Revision + 1
		p.state = next
	}
	return nil
}
