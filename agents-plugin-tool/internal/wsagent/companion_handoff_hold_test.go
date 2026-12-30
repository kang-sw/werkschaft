package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func stageCompanionHeldTarget(t *testing.T, r *Runner, source string) *conv {
	t.Helper()
	rec, ok := r.CompanionRecord(source)
	if !ok {
		t.Fatal("missing source")
	}
	st, err := r.CreateLead(rec.Backend, rec.Root, LeadOptions{
		CompanionRole:          rec.CompanionRole,
		CompanionSystemPrompt:  brainHead("Replacement"),
		CompanionHandoffSource: source,
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.open(st.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsCompanionHandoffHeld(st.ID) {
		t.Fatal("recipient activated before publication")
	}
	return c
}

func companionHeldSend(t *testing.T, c *conv, entry wsinbox.Entry) string {
	t.Helper()
	name, _, err := wsinbox.Send(c.inbox, entry, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.do(func() { c.inboxChanged(); c.kick() })
	return name
}

func companionHeldRecord(t *testing.T, c *conv) Record {
	t.Helper()
	rec, err := readRecord(c.dir)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestCompanionHeldTransferRetriesSameRecipient(t *testing.T) {
	f := newCompanionPooledFixture(t)
	f.begin(t)
	dst := stageCompanionHeldTarget(t, f.r, f.id)
	mail := newFakeMail()
	f.c.do(func() { f.r.opts.Mail = mail })
	oldAttach, newAttach := wsinbox.AttachmentsDir(f.c.inbox), wsinbox.AttachmentsDir(dst.inbox)
	if err := os.MkdirAll(oldAttach, 0o700); err != nil {
		t.Fatal(err)
	}
	imageName, textName, unusedName := "0123456789abcdef-1.png", "0123456789abcdef-2.txt", "0123456789abcdef-3.txt"
	for name, data := range map[string]string{imageName: "fixture image bytes", textName: "fixture text bytes", unusedName: "unrelated old upload"} {
		if err := os.WriteFile(filepath.Join(oldAttach, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Literal prose and the length-framed preview contain a source path too.
	// Only the parsed attachment header may change its address.
	literal := "literal path stays: " + filepath.Join(oldAttach, textName)
	block, err := wsinbox.TextFileBlock(2, "fixture.txt", filepath.Join(oldAttach, textName), []byte(literal))
	if err != nil {
		t.Fatal(err)
	}
	queued := "queued steer fixture\n" + literal + "\n" + block + "\n" + wsinbox.ImageLine(1, filepath.Join(oldAttach, imageName))
	f.c.do(func() {
		if err := f.c.update(func(rec *Record) {
			rec.Queued = append(rec.Queued, QueuedInput{Text: queued, Operator: true})
			rec.Reports = append(rec.Reports, "durable local report fixture")
			rec.Mail = append(rec.Mail, "durable claimed mail fixture")
		}); err != nil {
			t.Error(err)
		}
	})
	claimedName := companionHeldSend(t, f.c, wsinbox.Entry{Parts: []string{"orphan claimed inbox fixture"}, User: true})
	held, err := wsinbox.Held(f.c.inbox)
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := wsinbox.ClaimInputs(f.c.inbox, held)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim fixture=%+v err=%v", claimed, err)
	}
	steerName := companionHeldSend(t, f.c, wsinbox.Entry{Parts: []string{"held steer fixture", block}, Images: []string{filepath.Join(oldAttach, imageName)}, User: true})
	steerName, err = wsinbox.Steer(f.c.inbox, steerName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Send(f.id, "held user fixture"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Send(dst.id, "recipient own input fixture"); err != nil {
		t.Fatal(err)
	}
	// Seed a recipient-local queue and mail suffix too, so prefix replacement
	// on retry cannot accidentally erase input addressed to the recipient.
	dst.do(func() {
		if err := dst.update(func(rec *Record) {
			rec.Queued = append(rec.Queued, QueuedInput{Text: "recipient own queue fixture"})
			rec.Mail = append(rec.Mail, "recipient own mail fixture")
		}); err != nil {
			t.Error(err)
		}
	})
	firstErr := errors.New("fixture binding failure")
	published, binds := 0, 0
	err = f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, func() error {
		binds++
		saved, err := readRecord(dst.dir)
		if err != nil {
			return err
		}
		if len(saved.Queued) != 2 || saved.CompanionHandoffAccepted == nil {
			t.Error("bind ran before recipient input was durable")
		}
		return firstErr
	}, func() { published++ })
	if !errors.Is(err, firstErr) || published != 0 {
		t.Fatalf("failed bind err=%v publications=%d", err, published)
	}
	if got, ok := f.r.CompanionHandoffDestination(f.id); !ok || got.ReplyID != dst.id {
		t.Fatalf("retry lost staged recipient: %+v %v", got, ok)
	}
	if !f.r.IsCompanionHandoffHeld(f.id) || companionHeldRecord(t, f.c).ClosedAt != "" {
		t.Fatal("failed bind retired the source")
	}
	accepted := companionHeldRecord(t, dst)
	if len(accepted.Queued) != 2 || len(accepted.Mail) != 2 || len(accepted.Reports) != 1 {
		t.Fatalf("staged record=%+v", accepted)
	}
	wantQueued := strings.Replace(queued, ` path="`+filepath.Join(oldAttach, textName)+`"`, ` path="`+filepath.Join(newAttach, textName)+`"`, 1)
	wantQueued = strings.Replace(wantQueued, wsinbox.ImageLine(1, filepath.Join(oldAttach, imageName)), wsinbox.ImageLine(1, filepath.Join(newAttach, imageName)), 1)
	if accepted.Queued[0].Text != wantQueued || !strings.Contains(accepted.Queued[0].Text, literal) {
		t.Fatal("attachment rewriting changed literal or preview bytes")
	}
	heldDst, err := wsinbox.Held(dst.inbox)
	if err != nil {
		t.Fatal(err)
	}
	steerFound := false
	for _, rec := range heldDst {
		if rec.Name != steerName {
			continue
		}
		steerFound = true
		if !rec.Entry.Steer || !rec.Entry.User || !reflect.DeepEqual(rec.Entry.Images, []string{filepath.Join(newAttach, imageName)}) {
			t.Fatalf("steer metadata=%+v", rec.Entry)
		}
		if !strings.Contains(strings.Join(rec.Entry.Parts, "\n"), literal) {
			t.Fatal("inbox preview text changed")
		}
	}
	if !steerFound {
		t.Fatal("held steer was not copied")
	}
	claims, err := wsinbox.PendingClaims(dst.inbox, nil)
	if err != nil || len(claims) != 1 || claims[0].Name != claimedName {
		t.Fatalf("recipient claims=%+v err=%v", claims, err)
	}
	for _, name := range []string{imageName, textName} {
		srcBytes, err := os.ReadFile(filepath.Join(oldAttach, name))
		if err != nil {
			t.Fatal(err)
		}
		dstBytes, err := os.ReadFile(filepath.Join(newAttach, name))
		if err != nil || !slices.Equal(dstBytes, srcBytes) {
			t.Fatalf("attachment %s changed: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(newAttach, unusedName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("copied unrelated upload: %v", err)
	}
	f.c.do(func() { f.c.inboxChanged(); f.c.kick() })
	dst.do(func() { dst.inboxChanged(); dst.kick() })
	starts, _, _ := f.b.snapshot()
	if len(starts) != 1 {
		t.Fatalf("failed binding started a process: %d", len(starts))
	}
	// A second input after failed staging must join the same destination.
	if _, err := f.r.Send(f.id, "source retry input fixture"); err != nil {
		t.Fatal(err)
	}
	err = f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, func() error {
		binds++
		mail.mu.Lock()
		mail.queued[f.c.record().WSKey] = []ClaimedMail{{Text: "mail arriving during bind fixture"}}
		mail.mu.Unlock()
		// Staging already copied the immutable upload. The second sweep
		// must use its copy memo rather than reopening the source file.
		return os.Remove(filepath.Join(oldAttach, imageName))
	}, func() {
		published++
		rec := dst.record()
		if !slices.Contains(rec.Mail, "mail arriving during bind fixture") {
			t.Error("post-bind mail sweep missed late mail")
		}
		if f.c.record().CompanionHandoffTarget != dst.id {
			t.Error("publication preceded durable source witness")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if binds != 2 || published != 1 {
		t.Fatalf("binds=%d publications=%d", binds, published)
	}
	if f.c.record().ClosedAt == "" || dst.record().CompanionHandoffSource != "" || f.r.IsCompanionHandoffHeld(dst.id) {
		t.Fatal("commit did not retire source and activate recipient")
	}
	if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, func() error { binds++; return nil }, func() { published++ }); err != nil {
		t.Fatal(err)
	}
	if binds != 2 || published != 1 {
		t.Fatal("completed commit repeated external binding/publication")
	}
	wstestutil.Wait(t, "replacement accepts transferred input", func() (bool, string) {
		starts, _, _ := f.b.snapshot()
		p := f.b.latest()
		if p == nil || len(starts) != 2 {
			return false, fmt.Sprintf("starts=%d", len(starts))
		}
		sends, _ := p.sent()
		return len(sends) > 0, fmt.Sprintf("sends=%q", sends)
	})
	dst.do(func() { dst.inboxChanged(); dst.kick() })
	sends, _ := f.b.latest().sent()
	all := strings.Join(sends, "\n")
	for _, text := range []string{"queued steer fixture", "durable local report fixture", "durable claimed mail fixture", "orphan claimed inbox fixture", "held steer fixture", "held user fixture", "recipient own input fixture", "recipient own queue fixture", "recipient own mail fixture", "source retry input fixture", "mail arriving during bind fixture"} {
		if count := strings.Count(all, text); count != 1 {
			t.Fatalf("%q delivered %d times; sends=%q", text, count, sends)
		}
	}
}

func restartCompanionHeldFixture(t *testing.T, f *companionPooledFixture) *Runner {
	t.Helper()
	f.r.Close()
	r := NewRunner(f.r.opts)
	r.SetCompanionPromptSource(&fakePromptSource{head: brainHead("Replacement")})
	r.Start(nil)
	t.Cleanup(r.Close)
	return r
}

func TestCompanionHeldRestartUnwiredRequiresReplacement(t *testing.T) {
	f := newCompanionPooledFixture(t)
	f.begin(t)
	if _, err := f.r.Send(f.id, "restart buffered fixture"); err != nil {
		t.Fatal(err)
	}
	r := restartCompanionHeldFixture(t, f)
	if !r.IsCompanionHandoffHeld(f.id) {
		t.Fatal("restart forgot durable hold")
	}
	fold, err := r.BeginCompanionHandoff(f.id)
	if err != nil || fold != nil || !r.IsCompanionHandoffHeld(f.id) {
		t.Fatalf("unwired restart Begin=%v err=%v hold=%v", fold, err, r.IsCompanionHandoffHeld(f.id))
	}
	source, err := r.open(f.id)
	if err != nil {
		t.Fatal(err)
	}
	source.do(func() { source.inboxChanged(); source.kick() })
	starts, _, _ := f.b.snapshot()
	if len(starts) != 1 {
		t.Fatal("restart resumed held predecessor")
	}
	cp, carry, err := r.CompanionHandoffCarry(f.id, "")
	if err != nil || cp == "" {
		t.Fatalf("restart mechanical carry=%q err=%v", cp, err)
	}
	dst := stageCompanionHeldTarget(t, r, f.id)
	if _, err := r.SeedCompanionRing(dst.id, carry); err != nil {
		t.Fatal(err)
	}
	published := 0
	if err := r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { published++ }); err != nil {
		t.Fatal(err)
	}
	if published != 1 {
		t.Fatal("restart did not publish once")
	}
	wstestutil.Wait(t, "restart recipient gets held input", func() (bool, string) {
		starts, _, _ := f.b.snapshot()
		if len(starts) != 2 {
			return false, fmt.Sprintf("starts=%d", len(starts))
		}
		sends, _ := f.b.latest().sent()
		return strings.Count(strings.Join(sends, "\n"), "restart buffered fixture") == 1, fmt.Sprintf("sends=%q", sends)
	})
}

func TestCompanionHeldRestartAfterBindingFailure(t *testing.T) {
	f := newCompanionPooledFixture(t)
	f.begin(t)
	dst := stageCompanionHeldTarget(t, f.r, f.id)
	if _, err := f.r.Send(f.id, "restart retry fixture"); err != nil {
		t.Fatal(err)
	}
	bindErr := errors.New("fixture bind failed")
	if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, func() error { return bindErr }, func() { t.Error("published failed binding") }); !errors.Is(err, bindErr) {
		t.Fatal(err)
	}
	r := restartCompanionHeldFixture(t, f)
	target, ok := r.CompanionHandoffDestination(f.id)
	if !ok || target.ReplyID != dst.id || target.CompanionHandoffSource != f.id {
		t.Fatalf("restart target=%+v found=%v", target, ok)
	}
	if !r.IsCompanionHandoffHeld(dst.id) || !r.IsCompanionHandoffHeld(f.id) {
		t.Fatal("restart activated an incomplete handoff")
	}
	if _, err := r.BeginCompanionHandoff(f.id); err != nil {
		t.Fatal(err)
	}
	published := 0
	if err := r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { published++ }); err != nil {
		t.Fatal(err)
	}
	if published != 1 {
		t.Fatal("retry publication count differs")
	}
	wstestutil.Wait(t, "restarted staged recipient accepts original input once", func() (bool, string) {
		starts, _, _ := f.b.snapshot()
		if len(starts) != 2 {
			return false, fmt.Sprintf("starts=%d", len(starts))
		}
		sends, _ := f.b.latest().sent()
		return strings.Count(strings.Join(sends, "\n"), "restart retry fixture") == 1, fmt.Sprintf("sends=%q", sends)
	})
}

func TestCompanionHeldCancelAndCloseNeverPublish(t *testing.T) {
	for _, mode := range []string{"caller", "handoff", "source_close", "recipient_close"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			f.begin(t)
			dst := stageCompanionHeldTarget(t, f.r, f.id)
			if _, err := f.r.Send(f.id, "canceled handoff buffered fixture"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "caller":
				cancel()
			case "handoff":
				f.r.CancelCompanionHandoff(f.id)
			case "source_close":
				if _, err := f.r.CloseConversation(f.id); err != nil {
					t.Fatal(err)
				}
			case "recipient_close":
				if _, err := f.r.CloseConversation(dst.id); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			err := f.r.CommitCompanionHandoff(ctx, f.id, dst.id, func() error { called = true; return nil }, func() { called = true })
			if err == nil || called {
				t.Fatalf("canceled commit err=%v callback=%v", err, called)
			}
			if len(companionHandoffCuts(f.audit)) != 0 {
				t.Fatal("abandoned handoff wrote an audit cut")
			}
			if mode == "source_close" && dst.record().ClosedAt == "" {
				t.Fatal("explicit source close orphaned provisional recipient")
			}
			starts, _, _ := f.b.snapshot()
			if len(starts) != 1 {
				t.Fatal("canceled handoff launched replacement")
			}
		})
	}
}

func TestCompanionHeldRejectsInvalidAcceptedCounts(t *testing.T) {
	for _, field := range []string{"queued", "mail", "reports"} {
		t.Run(field, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			f.begin(t)
			dst := stageCompanionHeldTarget(t, f.r, f.id)
			dst.do(func() {
				if err := dst.update(func(rec *Record) {
					rec.CompanionHandoffAccepted = &companionHandoffAccepted{}
					switch field {
					case "queued":
						rec.CompanionHandoffAccepted.Queued = -1
					case "mail":
						rec.CompanionHandoffAccepted.Mail = -1
					case "reports":
						rec.CompanionHandoffAccepted.Reports = -1
					}
				}); err != nil {
					t.Error(err)
				}
			})
			called := false
			if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, func() error { called = true; return nil }, func() { called = true }); err == nil || called {
				t.Fatalf("invalid count err=%v callback=%v", err, called)
			}
		})
	}
}

func TestCompanionHeldDurableWitnessFinishesClosedSourceAfterRestart(t *testing.T) {
	f := newCompanionPooledFixture(t)
	f.begin(t)
	dst := stageCompanionHeldTarget(t, f.r, f.id)
	if _, err := f.r.Send(f.id, "witness restart input fixture"); err != nil {
		t.Fatal(err)
	}
	record := recordPath(dst.dir)
	backup := record + ".fixture-backup"
	var injectionErr error
	published := 0
	err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() {
		published++
		// Publication is the causal boundary: both durable input sweeps and
		// Source.Target precede it. Refuse only the following activation write.
		injectionErr = os.Rename(record, backup)
		if injectionErr == nil {
			injectionErr = os.Mkdir(record, 0o700)
		}
	})
	if injectionErr != nil {
		t.Fatal(injectionErr)
	}
	if err == nil || published != 1 {
		t.Fatalf("activation failure err=%v publications=%d", err, published)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(backup, record); err != nil {
		t.Fatal(err)
	}
	source := companionHeldRecord(t, f.c)
	staged := companionHeldRecord(t, dst)
	if source.ClosedAt == "" || source.CompanionHandoffTarget != dst.id || staged.CompanionHandoffSource != f.id {
		t.Fatal("failed activation lost closed predecessor or durable witness")
	}
	for _, rec := range f.r.CompanionSessions(companionRoleWork) {
		if rec.ReplyID == f.id {
			t.Fatal("witness source remained adoptable")
		}
	}
	if sessions := f.r.CompanionSessions(companionRoleWork); len(sessions) != 1 || sessions[0].ReplyID != dst.id {
		t.Fatalf("staged witness recipient not adoptable: %+v", sessions)
	}
	dst.do(func() { dst.inboxChanged(); dst.kick() })
	starts, _, _ := f.b.snapshot()
	if len(starts) != 1 {
		t.Fatal("failed activation started staged target")
	}
	r := restartCompanionHeldFixture(t, f)
	target, ok := r.CompanionHandoffDestination(f.id)
	if !ok || target.ReplyID != dst.id || target.CompanionHandoffSource != f.id {
		t.Fatalf("restored witness recipient=%+v found=%v", target, ok)
	}
	// The original source is already closed. Resume Commit directly from its
	// durable witness; Begin/refolding would correctly refuse that predecessor.
	if rec, ok := r.CompanionRecord(f.id); !ok || rec.ClosedAt == "" {
		t.Fatal("restart lost closed source record")
	}
	if err := r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { published++ }); err != nil {
		t.Fatal(err)
	}
	if published != 2 {
		t.Fatalf("new runtime publications=%d, want one per runtime", published)
	}
	if err := r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, func() { published++ }); err != nil {
		t.Fatal(err)
	}
	if published != 2 {
		t.Fatal("finished witness republished within runtime")
	}
	wstestutil.Wait(t, "witness recipient delivers once after restart", func() (bool, string) {
		starts, _, _ := f.b.snapshot()
		if len(starts) != 2 {
			return false, fmt.Sprintf("starts=%d", len(starts))
		}
		sends, _ := f.b.latest().sent()
		return strings.Count(strings.Join(sends, "\n"), "witness restart input fixture") == 1, fmt.Sprintf("sends=%q", sends)
	})
}

func TestCompanionHeldSuccessfulBindCancellation(t *testing.T) {
	for _, mode := range []string{"initial", "open_witness", "closed_witness", "publication_veto"} {
		t.Run(mode, func(t *testing.T) {
			f := newCompanionPooledFixture(t)
			fold := f.begin(t)
			close(f.pool.release)
			if _, _, err := fold.Fold(context.Background()); err != nil {
				t.Fatal(err)
			}
			dst := stageCompanionHeldTarget(t, f.r, f.id)
			const original = "bind cancellation retained input"
			if _, err := f.r.Send(f.id, original); err != nil {
				t.Fatal(err)
			}
			if mode == "open_witness" || mode == "closed_witness" {
				// Publication loses after the final receipt was saved. An open
				// source must be recopied on retry; a closed one must not be.
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if err := f.r.CommitCompanionHandoff(ctx, f.id, dst.id, nil, cancel); !errors.Is(err, context.Canceled) {
					t.Fatalf("seed witness: %v", err)
				}
				if companionHeldRecord(t, f.c).CompanionHandoffTarget != dst.id {
					t.Fatal("publication veto lost durable witness")
				}
				if mode == "closed_witness" {
					if _, err := f.r.CloseConversation(f.id); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			binds, publications := 0, 0
			err := f.r.CommitCompanionHandoff(ctx, f.id, dst.id, func() error {
				binds++
				if mode != "publication_veto" {
					cancel() // Successful irreversible binding loses to disable.
				}
				return nil
			}, func() {
				publications++
				cancel() // Refusal under the caller's immediate-disable fence.
			})
			wantPublications := 0
			if mode == "publication_veto" {
				wantPublications = 1
			}
			if !errors.Is(err, context.Canceled) || binds != 1 || publications != wantPublications {
				t.Fatalf("canceled bind err=%v binds=%d publications=%d", err, binds, publications)
			}
			if dst.companionPublished || !f.r.IsCompanionHandoffHeld(dst.id) {
				t.Fatal("canceled commit published or activated the recipient")
			}
			dst.do(func() { dst.inboxChanged(); dst.kick() })
			if starts, _, _ := f.b.snapshot(); len(starts) != 1 || len(companionHandoffCuts(f.audit)) != 0 {
				t.Fatal("canceled commit started replacement or recorded an audit cut")
			}
			const late = "old address after durable receipt"
			if mode != "closed_witness" {
				if _, err := f.r.Send(f.id, late); err != nil {
					t.Fatal(err)
				}
				if _, err := f.r.BeginCompanionHandoff(f.id); err != nil {
					t.Fatal(err)
				}
			}
			if target, ok := f.r.CompanionHandoffDestination(f.id); !ok || target.ReplyID != dst.id {
				t.Fatal("retry changed the irreversible binding recipient")
			}
			publications = 0
			publish := func() { publications++ }
			if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, publish); err != nil {
				t.Fatal(err)
			}
			if err := fold.RecordCut(); err != nil {
				t.Fatal(err)
			}
			if err := f.r.CommitCompanionHandoff(context.Background(), f.id, dst.id, nil, publish); err != nil {
				t.Fatal(err)
			}
			if publications != 1 || len(companionHandoffCuts(f.audit)) != 1 {
				t.Fatal("retry repeated publication or lost its audit cut")
			}
			wstestutil.Wait(t, "same recipient consumes retained input once", func() (bool, string) {
				starts, _, _ := f.b.snapshot()
				if len(starts) != 2 {
					return false, fmt.Sprintf("starts=%d", len(starts))
				}
				sends, _ := f.b.latest().sent()
				text := strings.Join(sends, "\n")
				ok := strings.Count(text, original) == 1 && (mode == "closed_witness" || strings.Count(text, late) == 1)
				return ok, fmt.Sprintf("sends=%q", sends)
			})
		})
	}
}
