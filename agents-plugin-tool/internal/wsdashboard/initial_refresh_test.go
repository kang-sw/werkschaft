package wsdashboard

import (
	"github.com/kang-sw/devenv/internal/wstestutil"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInitialRefreshNoIndex(t *testing.T) {
	d := &Daemon{}
	select {
	case <-d.InitialRefreshDone():
	default:
		t.Fatal("no-index refresh signal is open")
	}
}

func TestInitialRefreshDone(t *testing.T) {
	d, err := StartDaemon(DaemonOptions{Dir: t.TempDir(), Home: t.TempDir(), Sessions: emptySessionSource{}})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	wstestutil.WaitSignal(t, "initial index refresh", d.InitialRefreshDone())
	if !d.Index().Loaded() {
		t.Fatal("refresh signal preceded loaded index")
	}
}

type blockedInitialSource struct {
	entered chan struct{}
	release chan struct{}
	reads   atomic.Int32
}

func (s *blockedInitialSource) ReadSession(Registration) (SessionData, bool, error) {
	s.reads.Add(1)
	close(s.entered)
	<-s.release
	return SessionData{}, false, nil
}
func TestInitialRefreshWaitsForSingleRead(t *testing.T) {
	dir := t.TempDir()
	register(t, dir, "initialrefresh", t.TempDir(), time.Now())
	source := &blockedInitialSource{entered: make(chan struct{}), release: make(chan struct{})}
	d, err := StartDaemon(DaemonOptions{Dir: dir, Home: t.TempDir(), Sessions: source, PollInterval: time.Hour})
	if err != nil {
		close(source.release)
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { close(source.release) }) }
	defer d.Close()
	defer release()
	wstestutil.WaitSignal(t, "initial refresh entered source", source.entered)
	select {
	case <-d.InitialRefreshDone():
		t.Fatal("refresh completed before source returned")
	default:
	}
	release()
	wstestutil.WaitSignal(t, "initial refresh finished", d.InitialRefreshDone())
	if got := source.reads.Load(); got != 1 {
		t.Fatalf("initial reads = %d, want 1", got)
	}
}
