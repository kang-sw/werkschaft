package wsdashboard

import (
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestComposerSubmissionsRaceCloseWithoutWaitGroupMisuse(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated daemon shutdown with concurrent submissions")
	}

	for round := 0; round < 5; round++ {
		f := startComposerFixture(t)
		var wg sync.WaitGroup
		var accepted sync.Map
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				id := fmt.Sprintf("race-%02d-%02d-xx", round, i)
				if res := composerPost(f.d, id, "!true"); res.Code == http.StatusAccepted {
					accepted.Store(id, true)
				}
			}()
		}
		f.d.Close()
		wg.Wait()
		// Whatever was admitted ran to its end before Close returned.
		accepted.Range(func(k, _ any) bool {
			if card := decodeCard(t, composerGet(f.d, "/s/livesession/composer-exec/"+k.(string))); card.Phase == "running" {
				t.Errorf("%v still running after Close", k)
			}
			return true
		})
	}
}

// TestComposerCloseRacesBinding: a Close that races SetComposerExec never leaves
// the loop registered past the wait, and a daemon that has closed publishes no
// service.
func TestComposerCloseRacesBinding(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated daemon shutdown and composer binding races")
	}

	// Closed first: nothing is published and no loop starts.
	f := startPageFixture(t)
	f.d.Close()
	f.d.SetComposerExec(&composerFake{jobs: map[string]ComposerJob{}})
	if f.d.composer.svc.Load() != nil {
		t.Fatal("a closed daemon published the composer service")
	}
	// Racing: whichever wins, no goroutine outlives Close's wait.
	for round := 0; round < 20; round++ {
		f := startPageFixture(t)
		bound := make(chan struct{})
		go func() {
			f.d.SetComposerExec(&composerFake{jobs: map[string]ComposerJob{}})
			close(bound)
		}()
		f.d.Close()
		<-bound
		done := make(chan struct{})
		go func() { f.d.composer.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("the composer loop outlived Close")
		}
	}
}
