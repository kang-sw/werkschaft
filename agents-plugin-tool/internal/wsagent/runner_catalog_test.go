package wsagent

import (
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestInstalledCatalogHashSnapshot(t *testing.T) {
	t.Parallel()
	const replyID = "resident"
	c := &conv{reqs: make(chan func()), done: make(chan struct{})}
	r := &Runner{convs: map[string]*conv{replyID: c}, parked: map[string]bool{"parked": true}}
	for _, id := range []string{"", "unknown", "parked", replyID} {
		if hash, ok := r.InstalledCatalogHash(id); hash != "" || ok {
			t.Fatalf("uninstalled %q: %q, %v", id, hash, ok)
		}
	}
	if hash, ok := (*Runner)(nil).InstalledCatalogHash(replyID); hash != "" || ok {
		t.Fatalf("nil runner: %q, %v", hash, ok)
	}
	c.setStatus(func() { c.installedCatalogHash = "installed" })

	// Keep the conversation actor inside a request while its MCP caller reads
	// the snapshot. Waiting for c.do here would deadlock the backend's call.
	entered, release, loopDone, requestDone := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "catalog snapshot actor done", loopDone)
		wstestutil.WaitSignal(t, "catalog snapshot request done", requestDone)
	})
	go func() {
		defer close(loopDone)
		defer close(c.done)
		fn := <-c.reqs
		fn()
	}()
	go func() {
		defer close(requestDone)
		c.do(func() {
			close(entered)
			<-release
		})
	}()
	wstestutil.WaitSignal(t, "catalog snapshot actor blocked", entered)
	readDone := make(chan struct{})
	var hash string
	var known bool
	go func() {
		defer close(readDone)
		hash, known = r.InstalledCatalogHash(replyID)
	}()
	wstestutil.WaitSignal(t, "catalog snapshot without actor", readDone)
	if hash != "installed" || !known {
		t.Fatalf("installed snapshot = %q, %v", hash, known)
	}
}

func TestInstalledCatalogHashConcurrentPublication(t *testing.T) {
	t.Parallel()
	const replyID = "resident"
	c := &conv{}
	r := &Runner{convs: map[string]*conv{replyID: c}}
	start := make(chan struct{})
	done := make(chan struct{})
	badReads := make(chan string, 1)
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			<-start
			for range 1000 {
				hash, known := r.InstalledCatalogHash(replyID)
				if known != (hash == "installed") || hash != "" && hash != "installed" {
					select {
					case badReads <- hash:
					default:
					}
				}
			}
		}()
	}
	go func() {
		defer close(done)
		<-start
		for range 1000 {
			// Same publication lock as startLead; attach clears the hash.
			c.setStatus(func() { c.installedCatalogHash = "installed" })
			c.setStatus(func() { c.installedCatalogHash = "" })
		}
	}()
	close(start)
	wstestutil.WaitSignal(t, "catalog publication writer", done)
	readers.Wait()
	select {
	case hash := <-badReads:
		t.Fatalf("inconsistent published hash/known pair: %q", hash)
	default:
	}
	if hash, known := r.InstalledCatalogHash(replyID); hash != "" || known {
		t.Fatalf("cleared snapshot = %q, %v", hash, known)
	}
}
