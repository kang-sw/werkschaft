package wsagent

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Take the crash image before Close can settle the request. As in
// TestSilentReportLegacyReopen the frozen record codec performs an unrelated
// rewrite. Its unknown members carry the public executor fields, which were
// already recognized by the pre-router release. The held/claim readers and
// filename grammar are unchanged from 9baba7fe76.
func (f *boardRunnerFixture) legacyBoardImage(t *testing.T, w silentWorker) string {
	t.Helper()
	old := f.legacyImage(t, w)
	if string(old.unknown["board_sidecar_enabled"]) != "true" || string(old.unknown["board_sidecar_key"]) != "\"ordinary-binding\"" || old.unknown["board_sidecar_request"] != nil {
		t.Fatal("private route changed public sidecar state")
	}
	old.Label = "edited by legacy writer"
	raw := mustJSON(t, old)
	for _, v := range []string{f.spy.request.Input.ID(), f.spy.request.Input.Entry.Parts[0], f.spy.report} {
		if bytes.Contains(raw, []byte(v)) {
			t.Fatal("private request or report persisted in Lead record")
		}
	}
	root := t.TempDir()
	dir := wsdashboard.SessionDir(root, old.ReplyID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recordPath(dir), raw, 0600); err != nil {
		t.Fatal(err)
	}
	inbox := wsinbox.Dir(dir)
	if _, err := os.Stat(f.c.inbox); err == nil {
		if err := os.CopyFS(inbox, os.DirFS(f.c.inbox)); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if names, err := wsinbox.ClaimNames(inbox); err != nil || len(names) != 0 {
		t.Fatalf("legacy claims %v %v", names, err)
	}
	return root
}

func (f *boardRunnerFixture) reopenBoard(t *testing.T, root, generation string) {
	t.Helper()
	f.config.Dir, f.dir = root, root
	f.config.Holders.(*fakeHolders).restart()
	f.start()
	wstestutil.WaitSignal(t, "successor startup", f.runner.rejoined)
	f.c = f.runner.resident(f.lead.ReplyID)
	if f.c == nil || !f.c.do(func() {}) {
		t.Fatal("Lead was not restored")
	}
	rec := f.c.record()
	if !rec.BoardSidecarEnabled || rec.BoardSidecarRequest != "" || rec.BoardSidecarKey != f.lead.BoardSidecarKey {
		t.Fatal("reopen changed ordinary executor binding")
	}
	h := f.runner.RouterHistory(f.c.id)
	if h.Generation == "" || h.Generation == generation || h.Revision != 0 || len(h.Cards) != 0 || f.runner.SetRouterDismissed(f.c.id, generation, f.spy.request.Input.ID(), true) {
		t.Fatal("stale RAM history survived restart")
	}
	if block, _ := f.c.passive.render(rec.OpenGen); block != "" {
		t.Fatalf("revived passive route %s", block)
	}
}

func TestRouterBoardLegacyReopen(t *testing.T) {
	for _, tc := range []string{"active-direct", "abnormal-direct", "interrupted-pre", "published-pre"} {
		t.Run(tc, func(t *testing.T) {
			f := newBoardRunner(t)
			if err := f.runner.BindBoardSidecar(f.lead.WSKey, "", "ordinary-binding"); err != nil {
				t.Fatal(err)
			}
			f.lead = f.c.record()
			pre := tc == "interrupted-pre" || tc == "published-pre"
			target, e := boardDirect, routerQuestion(boardQuestion)
			if pre {
				target, e = boardPre, boardDecisionInput()
			}
			// T2 invalidation runs after publish and before releasing the reservation.
			g := newGate(t, func() {})
			if tc == "published-pre" {
				f.runner.SetUserRouter(f.pool, func(id string) {
					if _, rev := f.runner.RouterRevision(id); rev == 3 {
						g.wait()
					}
				})
			}
			b, route := f.admit(t, target, e)
			generation, _ := f.runner.RouterRevision(f.c.id)
			w := f.launch(t, route)
			original := f.spy.request.Input
			report := "interrupted after e16"
			switch tc {
			case "abnormal-direct":
				w.p.exit()
				f.settled(t, b, TurnInterrupted)
				f.gone(t, w)
			case "interrupted-pre":
				if err := f.spy.request.Checkpoint(report); err != nil {
					t.Fatal(err)
				}
			case "published-pre":
				report = f.spy.report
				if h := f.runner.RouterHistory(f.c.id); len(h.Cards) != 1 || h.Cards[0].Dismissed {
					t.Fatalf("running pre card hidden: %+v", h)
				}
				w.p.reply("unverified model prose")
				g.awaitEntered(t)
				if h := f.runner.RouterHistory(f.c.id); h.Revision != 3 || len(h.Cards) != 1 || !h.Cards[0].Dismissed {
					t.Fatalf("notify before dismissal: %+v", h)
				}
				if err := f.spy.request.Checkpoint("duplicate interruption"); !errors.Is(err, wsinbox.ErrGone) {
					t.Fatalf("late checkpoint %v", err)
				}
			}
			root := f.legacyBoardImage(t, w)
			inbox := wsinbox.Dir(wsdashboard.SessionDir(root, f.c.id))
			held, err := wsinbox.Held(inbox)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "published-pre" {
				if len(held) != 1 || held[0].ID() != original.ID() {
					t.Fatalf("lost published decision %+v", held)
				}
			} else if len(held) != 0 {
				t.Fatalf("legacy reader saw hidden work %+v", held)
			}
			f.runner.BeginShutdown()
			g.release()
			f.runner.Close()
			wstestutil.WaitSignal(t, "shutdown released board", b.done)
			f.gone(t, w)
			if f.spy.finishes != 1 || f.spy.releases != 1 || f.backend.startCount() != 1 {
				t.Fatal("duplicate settlement or Lead wake on shutdown")
			}
			var newer wsinbox.Record
			if pre {
				// Legacy answer replay is independent of delivery. A later answer on a
				// different topic must not supply the original input's ID or chip time.
				checkBoardJournal(t, inbox, original)
				m, err := wsinbox.StageMessage(wsinbox.Entry{User: true, Parts: []string{"new topic"}, Chips: []wsinbox.Chip{{ID: "99", Answer: "b"}}}, time.UnixMilli(original.Entry.SentAt+1000), true)
				if err != nil {
					t.Fatal(err)
				}
				id, routed, err := m.Commit(inbox, false, nil)
				if err != nil || routed || id <= original.ID() {
					t.Fatalf("newer answer %q %v %v", id, routed, err)
				}
				newer = wsinbox.Record{Name: id + ".json", Entry: m.Entry()}
			}
			f.reopenBoard(t, root, generation)
			if f.c.record().Label != "edited by legacy writer" {
				t.Fatal("legacy rewrite lost")
			}
			if _, ok := f.runner.RecordByReplyID(w.c.id); ok || f.runner.RouterTranscriptOwns(w.c.id, f.spy.key, f.c.id) {
				t.Fatal("restored private worker")
			}
			if pre {
				f.checkForward(t, report, newer)
				checkBoardJournal(t, inbox, newer)
			} else {
				f.gone(t, w)
				if f.backend.startCount() != 1 || f.spy.attempts != 1 {
					t.Fatal("restarted direct execution or woke Lead")
				}
			}
		})
	}
}

func TestRouterBoardShutdownBeforeStart(t *testing.T) {
	for _, target := range []string{boardPre, boardDirect} {
		t.Run(target, func(t *testing.T) {
			f := newBoardRunner(t)
			e := routerQuestion(boardQuestion)
			if target == boardPre {
				e = boardDecisionInput()
			}
			b, route := f.admit(t, target, e)
			generation, _ := f.runner.RouterRevision(f.c.id)
			f.runner.Close()
			wstestutil.WaitSignal(t, "admitted route joined shutdown", b.done)
			route.Start()
			if f.spy.finishes != 1 || f.spy.result.Status != TurnInterrupted || f.spy.releases != 1 || f.backend.startCount() != 0 {
				t.Fatal("late start escaped shutdown")
			}
			held, err := wsinbox.Held(f.c.inbox)
			if err != nil {
				t.Fatal(err)
			}
			if target == boardDirect {
				if len(held) != 0 {
					t.Fatal("interrupted direct queued work")
				}
			} else if len(held) != 1 || held[0].ID() != b.card.ID || !reflect.DeepEqual(held[0].Entry.Chips, f.spy.request.Input.Entry.Chips) {
				t.Fatal("interrupted pre lost the stamped decision")
			}
			f.reopenBoard(t, f.dir, generation)
			if target == boardDirect {
				f.quiet(t)
				if f.backend.startCount() != 0 {
					t.Fatal("direct woke Lead on restart")
				}
			} else {
				body := f.backend.waitProc(t, 0).nextSent(t)
				if !strings.Contains(body, held[0].Entry.Text()) || f.spy.attempts != 1 || f.backend.start(0).Lead == nil {
					t.Fatalf("restart delivery %q", body)
				}
			}
		})
	}
}
