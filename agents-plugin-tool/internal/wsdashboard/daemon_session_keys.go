package wsdashboard

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

const (
	sessionImportInitialBackoff = 100 * time.Millisecond
	sessionImportMaxBackoff     = 30 * time.Second
)

type sessionKeyStore interface {
	BindSessions(cacheRoot string) error
	ImportSessions(context.Context) error
	Close() error
}

type sessionRefreshNudges interface {
	RefreshSessions()
}

type leadNudgesLifecycle interface {
	Start()
	Close()
}

// sessionNudgeAdapter serializes RefreshSessions against LeadNudges.Close so
// background import completion never races or runs after nudge teardown.
type sessionNudgeAdapter struct {
	inner     leadNudgesLifecycle
	refresher sessionRefreshNudges
	mu        sync.Mutex
	closed    bool
}

func wrapSessionNudgeAdapter(nudges leadNudgesLifecycle) (leadNudgesLifecycle, *sessionNudgeAdapter) {
	if nudges == nil {
		return nil, nil
	}
	refresher, ok := nudges.(sessionRefreshNudges)
	if !ok {
		return nudges, nil
	}
	adapter := &sessionNudgeAdapter{inner: nudges, refresher: refresher}
	return adapter, adapter
}

func (a *sessionNudgeAdapter) Start() {
	a.inner.Start()
}

func (a *sessionNudgeAdapter) Close() {
	a.mu.Lock()
	a.closed = true
	a.inner.Close()
	a.mu.Unlock()
}

func (a *sessionNudgeAdapter) refresh() {
	if a == nil || a.refresher == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	a.refresher.RefreshSessions()
}

// sessionKeyLifecycle owns the daemon's bound SessionKeys store, its
// post-Serve background importer, and its single under-lock Close.
type sessionKeyLifecycle struct {
	keys      sessionKeyStore
	log       io.Writer
	nudges    *sessionNudgeAdapter
	mu        sync.Mutex
	closing   bool
	started   bool
	done      chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc
	closeOnce sync.Once
}

func newSessionKeyLifecycle(keys sessionKeyStore, log io.Writer, nudges *sessionNudgeAdapter) *sessionKeyLifecycle {
	if log == nil {
		log = io.Discard
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &sessionKeyLifecycle{
		keys:   keys,
		log:    log,
		nudges: nudges,
		done:   make(chan struct{}),
		ctx:    ctx,
		cancel: cancel,
	}
}

func (m *sessionKeyLifecycle) startImport(stopCh <-chan struct{}) {
	m.mu.Lock()
	if m.closing || m.started {
		m.mu.Unlock()
		return
	}
	select {
	case <-stopCh:
		m.mu.Unlock()
		return
	default:
	}
	m.started = true
	m.mu.Unlock()

	go func() {
		defer close(m.done)
		stopWatchDone := make(chan struct{})
		stopWatchExited := make(chan struct{})
		go func() {
			defer close(stopWatchExited)
			select {
			case <-stopCh:
				m.cancel()
			case <-m.ctx.Done():
			case <-stopWatchDone:
			}
		}()
		m.runImportLoop()
		close(stopWatchDone)
		<-stopWatchExited
	}()
}

func (m *sessionKeyLifecycle) runImportLoop() {
	backoff := sessionImportInitialBackoff
	for {
		if m.ctx.Err() != nil {
			return
		}
		err := m.keys.ImportSessions(m.ctx)
		if err == nil {
			if m.ctx.Err() == nil && m.nudges != nil {
				m.nudges.refresh()
			}
			return
		}
		if m.ctx.Err() != nil {
			return
		}
		fmt.Fprintf(m.log, "dashboard: import sessions: %v\n", err)
		timer := time.NewTimer(backoff)
		select {
		case <-m.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(2*backoff, sessionImportMaxBackoff)
	}
}

func (m *sessionKeyLifecycle) joinImport() {
	m.cancel()
	m.mu.Lock()
	m.closing = true
	started := m.started
	m.mu.Unlock()
	if started {
		<-m.done
	}
}

func (m *sessionKeyLifecycle) closeKeys() {
	m.closeOnce.Do(func() {
		m.joinImport()
		if err := m.keys.Close(); err != nil {
			fmt.Fprintf(m.log, "dashboard: close session store: %v\n", err)
		}
	})
}
