package main

import (
	"fmt"
	"io"
	"sync"

	"github.com/kang-sw/devenv/internal/wscodeindex"
	"github.com/kang-sw/devenv/internal/wsdostate"
	"github.com/kang-sw/devenv/internal/wsrationalecache"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// newDaemonRationaleCache is the one rationale.query commit cache the daemon
// shares with every hosted server. Lazy backfill stays off: the daemon enables
// it only after its delayed post-boot warm-up, so hosted queries before then
// only fall back to the bounded scan. The daemon closes it before its
// metadata store; the returned func (idempotent) covers a start that failed
// or never happened.
func newDaemonRationaleCache(logw io.Writer) (*wsrationalecache.Manager, func()) {
	m := wsrationalecache.NewManager(wsrationalecache.Options{State: wsstate.Options{}, Log: logw})
	return m, func() {
		if err := m.Close(); err != nil {
			fmt.Fprintf(logw, "dashboard: rationale cache close: %v\n", err)
		}
	}
}

// newDaemonCodeIndex is the one code index manager the daemon shares with
// every hosted server, so all sessions use one store handle and writer queue
// per clone and one parse cap. Creating it does no I/O; the first query of a
// clone opens that clone's store. The returned func (idempotent) cancels and
// joins running searches and GC, then closes the stores.
func newDaemonCodeIndex(logw io.Writer) (*wscodeindex.Manager, func()) {
	m := wscodeindex.NewManager()
	return m, func() {
		if err := m.Close(); err != nil {
			fmt.Fprintf(logw, "dashboard: code index close: %v\n", err)
		}
	}
}

func newDaemonDoStates(logw io.Writer) (*wsdostate.DoStateStores, func()) {
	stores := wsdostate.NewDoStateStores(wsdostate.Options{})
	var once sync.Once
	return stores, func() {
		once.Do(func() {
			if err := stores.Close(); err != nil {
				fmt.Fprintf(logw, "dashboard: do state close: %v\n", err)
			}
		})
	}
}
