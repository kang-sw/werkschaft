package mcp

import (
	"bytes"
	"runtime"
	"strconv"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// parkedMailBackstop is the lost-wake poll of the parked set; it reads memory.
const parkedMailBackstop = 5 * time.Minute

// parkedMailWatch is one WatchParked call: a parked child's one-shot mail
// wake. It owns no goroutine and writes no file (no listening marker).
type parkedMailWatch struct {
	key, root string
	firing    chan struct{} // guarded by LeadMailbox.pmu
	changed   func()
	peek      func() (wsmailbox.WaitResult, error)
}

// WatchParked calls changed once when the mailbox of key holds mail (also at
// once when it already does), until stop is called. Every parked key shares
// one goroutine, which wakes on the mailbox hub and on a slow backstop and
// peeks each key's queues in memory. Stop prevents future calls and waits for
// an in-flight changed call to return. A stop called on the scan goroutine
// (including from changed itself) does not wait for that call. If goroutine
// identity cannot be parsed, stop also skips waiting to avoid a deadlock.
func (m *LeadMailbox) WatchParked(root, key string, changed func()) (stop func()) {
	w := &parkedMailWatch{key: key, root: root, changed: changed}
	m.pmu.Lock()
	if m.parkedW == nil {
		m.parkedW = map[*parkedMailWatch]struct{}{}
		m.pkick = make(chan struct{}, 1)
	}
	m.parkedW[w] = struct{}{}
	start := !m.pRunning
	m.pRunning = true
	m.pmu.Unlock()
	if start {
		go m.parkedLoop()
	}
	select {
	case m.pkick <- struct{}{}:
	default:
	}
	return func() {
		m.pmu.Lock()
		delete(m.parkedW, w)
		empty := len(m.parkedW) == 0
		firing := w.firing
		wait := false
		if firing != nil {
			id := currentGoroutineID()
			// Unknown identity must favor re-entry safety over waiting.
			wait = id != 0 && id != m.pScanG
		}
		m.pmu.Unlock()
		if empty {
			select {
			case m.pkick <- struct{}{}:
			default:
			}
		}
		if wait {
			if m.parkedStopWaitHook != nil {
				m.parkedStopWaitHook()
			}
			<-firing
		}
	}
}

// currentGoroutineID reads only the runtime stack header; Go exposes no public
// goroutine identity API. Zero signals an unknown header and disables waiting.
func currentGoroutineID() uint64 {
	var buf [64]byte
	header := buf[:runtime.Stack(buf[:], false)]
	header, ok := bytes.CutPrefix(header, []byte("goroutine "))
	if !ok {
		return 0
	}
	end := bytes.IndexByte(header, ' ')
	if end < 0 {
		return 0
	}
	id, err := strconv.ParseUint(string(header[:end]), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func (m *LeadMailbox) parkedLoop() {
	m.pmu.Lock()
	m.pScanG = currentGoroutineID()
	m.pmu.Unlock()
	sub := m.wake.Subscribe()
	defer sub.Close()
	tick := time.NewTicker(parkedMailBackstop)
	defer tick.Stop()
	for {
		m.pmu.Lock()
		if len(m.parkedW) == 0 {
			m.pRunning = false
			m.pScanG = 0
			m.pmu.Unlock()
			return
		}
		m.pmu.Unlock()
		m.scanParked()
		m.pmu.Lock()
		if len(m.parkedW) == 0 {
			m.pRunning = false
			m.pScanG = 0
			m.pmu.Unlock()
			return
		}
		m.pmu.Unlock()
		select {
		case <-m.pkick:
		case <-sub.Hard():
		case <-sub.Nudge():
		case <-tick.C:
		}
	}
}

// scanParked peeks every parked key once and fires those holding mail.
func (m *LeadMailbox) scanParked() {
	m.pmu.Lock()
	watches := make([]*parkedMailWatch, 0, len(m.parkedW))
	for w := range m.parkedW {
		watches = append(watches, w)
	}
	m.pmu.Unlock()
	for _, w := range watches {
		if w.peek == nil {
			peek, err := wsmailbox.NewPeeker(wsmailbox.WaitTarget{SessionKey: w.key, Root: w.root, Paths: m.server.mailboxPaths(), Automatic: true})
			if err != nil {
				continue
			}
			w.peek = peek
		}
		result, err := w.peek()
		if err != nil || !result.Woke() {
			continue
		}
		m.pmu.Lock()
		_, live := m.parkedW[w]
		delete(m.parkedW, w)
		if live {
			w.firing = make(chan struct{})
		}
		m.pmu.Unlock()
		if live {
			w.changed()
			m.pmu.Lock()
			close(w.firing)
			w.firing = nil
			m.pmu.Unlock()
		}
	}
}
