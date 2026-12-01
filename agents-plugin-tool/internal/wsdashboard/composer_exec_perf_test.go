package wsdashboard

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fileOpLog records the composer's file operations between start and stop.
type fileOpLog struct {
	mu  sync.Mutex
	ops []string
}

func (l *fileOpLog) start() {
	fn := func(op string) { l.mu.Lock(); l.ops = append(l.ops, op); l.mu.Unlock() }
	composerFileHook.Store(&fn)
}

func (l *fileOpLog) stop() []string {
	composerFileHook.Store(nil)
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.ops
	l.ops = nil
	return out
}

// TestComposerInteractivePathsTouchNoFiles pins the performance contract:
// the route's acknowledgement, a card read, the list read, the session page
// and a settle tick make no composer file operation, and the file operations
// of a finalization and of a retention sweep are exactly the ones listed.
// (The localhost cookie guard's one stat per authenticated request is the
// common baseline of every route and is not the composer's.)
func TestComposerInteractivePathsTouchNoFiles(t *testing.T) {
	f := startComposerFixture(t)
	zero := 0
	big := []byte(strings.Repeat("p", 6000))
	f.svc.mu.Lock()
	f.svc.jobs["exec_async_p"] = ComposerJob{ExecID: "exec_async_p", Gen: 4, State: "running", Async: true}
	f.svc.launch = func(req ComposerLaunch) (ComposerJob, error) {
		if strings.HasPrefix(req.Line, "async") {
			return ComposerJob{ExecID: "exec_async_p", Gen: 4, State: "running", Async: true}, nil
		}
		if strings.HasPrefix(req.Line, "big") {
			return ComposerJob{ExecID: "exec_big_p", Gen: 4, State: "exited", ExitCode: &zero, Written: int64(len(big)), Output: big}, nil
		}
		return ComposerJob{ExecID: "exec_s_p", Gen: 4, State: "exited", ExitCode: &zero, Written: 3, Output: []byte("hi\n")}, nil
	}
	f.svc.mu.Unlock()
	var log fileOpLog
	t.Cleanup(func() { log.stop() })
	waitPhase := func(id, phase string) composerCard {
		t.Helper()
		var card composerCard
		wstestutil.Wait(t, "card "+id+" phase "+phase, func() (bool, string) {
			res := composerGet(f.d, "/s/livesession/composer-exec/"+id)
			if res.Code != http.StatusOK {
				return false, res.Body.String()
			}
			card = decodeCard(t, res)
			return card.Phase == phase, fmt.Sprintf("card = %+v", card)
		})
		return card
	}

	// Acknowledgement of a short send and its finalization (no file for 3 bytes).
	log.start()
	if res := composerPost(f.d, "perf-files-001", "!echo hi"); res.Code != http.StatusAccepted {
		t.Fatal(res.Body)
	}
	waitPhase("perf-files-001", "done")
	if ops := log.stop(); len(ops) != 0 {
		t.Fatalf("a short send made file operations: %v", ops)
	}

	// The oversize finalization writes one file atomically and nothing else
	// (retention is the background loop's, asked once).
	log.start()
	if res := composerPost(f.d, "perf-files-002", "!big"); res.Code != http.StatusAccepted {
		t.Fatal(res.Body)
	}
	waitPhase("perf-files-002", "done")
	// The loop's sweep, asked by the write, adds its listing and then one
	// stat for the file; "readdir" alone is observable mid-sweep, so wait for
	// the sweep's last operation.
	wstestutil.Wait(t, "the write's sweep", func() (bool, string) {
		log.mu.Lock()
		defer log.mu.Unlock()
		for _, op := range log.ops {
			if op == "stat" {
				return true, fmt.Sprint(log.ops)
			}
		}
		return false, fmt.Sprint(log.ops)
	})
	ops := log.stop()
	want := []string{"mkdir", "createtemp", "write", "close", "chmod", "rename", "readdir", "stat"}
	if !reflect.DeepEqual(ops, want) {
		t.Fatalf("oversize finalization + sweep file operations = %v, want %v", ops, want)
	}

	// Page and read paths, with a card shown: memory only.
	log.start()
	for i := 0; i < 5; i++ {
		composerGet(f.d, "/s/livesession/composer-exec")
		composerGet(f.d, "/s/livesession/composer-exec/perf-files-002")
		composerGet(f.d, "/s/livesession")
	}
	if ops := log.stop(); len(ops) != 0 {
		t.Fatalf("page, list and card reads made file operations: %v", ops)
	}

	// Conversion and the settle tick: memory only too.
	log.start()
	composerPost(f.d, "perf-files-003", "!async")
	waitPhase("perf-files-003", "async")
	// Only the background settle loop can propagate this terminal job to
	// the card. Observing done proves settling ran, independent of tick speed.
	f.svc.mu.Lock()
	f.svc.jobs["exec_async_p"] = ComposerJob{ExecID: "exec_async_p", Gen: 4, State: "exited", ExitCode: &zero, Async: true, Written: 3, Output: []byte("hi\n")}
	f.svc.mu.Unlock()
	card := waitPhase("perf-files-003", "done")
	if card.Error != "" || card.State != "exited" || card.Output != "hi\n" || card.ExitCode == nil || *card.ExitCode != 0 {
		t.Fatalf("settled async card = %+v", card)
	}
	if ops := log.stop(); len(ops) != 0 {
		t.Fatalf("a converted run's acknowledgement and settling made file operations: %v", ops)
	}
}
