package wsagent

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

func TestQuotaContinuationHTTPAuthAndLifecycle(t *testing.T) {
	t.Parallel()
	env := newQuotaEnv(t, nil, 0)
	id := env.createLead(BackendClaude)
	handler := env.runner.Handler()

	post := func(path, contentType, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(`{}`))
		req.Host = "127.0.0.1:29417"
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// 1. Remote/LAN viewer (!local) -> 404 on both schedule and cancel.
	env.trusted = func(*http.Request) (bool, bool) { return false, false }
	if rr := post("/agents/"+id+"/quota-continuation", "application/json", "http://127.0.0.1:29417"); rr.Code != http.StatusNotFound {
		t.Fatalf("remote schedule status = %d, want 404", rr.Code)
	}
	if rr := post("/agents/"+id+"/quota-continuation/cancel", "application/json", "http://127.0.0.1:29417"); rr.Code != http.StatusNotFound {
		t.Fatalf("remote cancel status = %d, want 404", rr.Code)
	}

	// 2. Local viewer with cross-origin (!own) -> 403.
	env.trusted = func(*http.Request) (bool, bool) { return true, false }
	if rr := post("/agents/"+id+"/quota-continuation", "application/json", "http://127.0.0.1:29417"); rr.Code != http.StatusForbidden {
		t.Fatalf("cross-origin schedule status = %d, want 403", rr.Code)
	}

	// 3. Non-JSON content type -> 403 (writeAllowed).
	env.trusted = func(*http.Request) (bool, bool) { return true, true }
	if rr := post("/agents/"+id+"/quota-continuation", "text/plain", "http://127.0.0.1:29417"); rr.Code != http.StatusForbidden {
		t.Fatalf("non-json schedule status = %d, want 403", rr.Code)
	}

	// 4. Not in usage-limit state -> 409 Conflict.
	if rr := post("/agents/"+id+"/quota-continuation", "application/json", "http://127.0.0.1:29417"); rr.Code != http.StatusConflict {
		t.Fatalf("schedule without usage limit status = %d, want 409 (%s)", rr.Code, rr.Body.String())
	}

	// Put lead in active usage-limit state.
	if _, err := env.runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	p := env.backend.proc(t, 0)
	first := p.nextSend(t)
	p.events <- Event{TurnStart: true, TurnID: first.TurnID}
	p.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "limit"}, TurnID: first.TurnID}
	p.events <- Event{TurnEnd: true, TurnError: "limit", TurnID: first.TurnID}
	env.waitIdle(id)

	// 5. Valid schedule -> 200 with State.QuotaContinuation populated.
	rr := post("/agents/"+id+"/quota-continuation", "application/json", "http://127.0.0.1:29417")
	if rr.Code != http.StatusOK {
		t.Fatalf("valid schedule status = %d, want 200 (%s)", rr.Code, rr.Body.String())
	}
	var st State
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.QuotaContinuation == nil || st.QuotaContinuation.Status != QuotaContinuationScheduled || !st.QuotaContinuation.Manual {
		t.Fatalf("schedule response QuotaContinuation = %+v", st.QuotaContinuation)
	}

	// 6. Valid cancel -> 200 with State.QuotaContinuation == nil.
	rr = post("/agents/"+id+"/quota-continuation/cancel", "application/json", "http://127.0.0.1:29417")
	if rr.Code != http.StatusOK {
		t.Fatalf("valid cancel status = %d, want 200 (%s)", rr.Code, rr.Body.String())
	}
	st = State{}
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.QuotaContinuation != nil {
		t.Fatalf("cancel response QuotaContinuation = %+v, want nil", st.QuotaContinuation)
	}
}

func TestQuotaContinuationInputRaceDuringFire(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"Runner.Send", "Runner.PageInput", "PageInputAfterFenceBeforeMu"} {
		t.Run(kind, func(t *testing.T) {
			env := newQuotaEnv(t, map[string]string{
				wsconfig.ItemAgentQuotaContinuation + ".claude": "auto",
			}, 0)
			id := env.createLead(BackendClaude)
			if _, err := env.runner.Send(id, "initial"); err != nil {
				t.Fatal(err)
			}
			p := env.backend.proc(t, 0)
			first := p.nextSend(t)
			p.events <- Event{TurnStart: true, TurnID: first.TurnID}
			p.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "limit", ResetsAt: env.currentNow().Add(5 * time.Minute).UnixMilli()}, TurnID: first.TurnID}
			p.events <- Event{TurnEnd: true, TurnError: "limit", TurnID: first.TurnID}
			env.waitIdle(id)

			// Inject concurrent user input in the target race window.
			c := env.runner.conv(id)
			var once sync.Once
			racedDone := make(chan error, 1)
			trigger := func() {
				once.Do(func() {
					go func() {
						if kind == "Runner.Send" {
							_, err := env.runner.Send(id, "user raced in")
							racedDone <- err
						} else {
							err := env.runner.PageInput(id, func() bool {
								_, _, werr := wsinbox.Send(c.inbox, wsinbox.Entry{Parts: []string{"page raced in"}, Operator: true}, env.currentNow())
								return werr == nil
							})
							racedDone <- err
						}
					}()
					if err := <-racedDone; err != nil {
						t.Errorf("concurrent %s failed: %v", kind, err)
					}
				})
			}
			c.do(func() {
				if kind == "PageInputAfterFenceBeforeMu" {
					c.onQuotaAfterFence = trigger
				} else {
					c.onQuotaBeforeSend = trigger
				}
			})

			env.advance(6 * time.Minute)
			env.timers.fire(t, 0)
			second := p.nextSend(t)
			if strings.Contains(second.Text, "[system]") {
				t.Fatalf("continuation prompt was co-mingled or injected after %s race: %q", kind, second.Text)
			}
			wantSub := "user raced in"
			if kind != "Runner.Send" {
				wantSub = "page raced in"
			}
			if !strings.Contains(second.Text, wantSub) {
				t.Fatalf("delivered prompt = %q, want %q", second.Text, wantSub)
			}
			env.quiesce(id)
			if st, _ := env.runner.Get(id); st.QuotaContinuation != nil {
				t.Fatalf("State.QuotaContinuation after %s race = %+v, want nil", kind, st.QuotaContinuation)
			}
			if host := env.hostOf(id); host != nil && host.QuotaContinuation != nil {
				t.Fatalf("Host.QuotaContinuation after %s race = %+v, want nil", kind, host.QuotaContinuation)
			}
			if rec := env.recordOf(id); rec.QuotaContinuation != nil {
				t.Fatalf("Record.QuotaContinuation after %s race = %+v, want nil", kind, rec.QuotaContinuation)
			}
		})
	}
}

func TestQuotaContinuationMailChangedAutoCancelAndDelivery(t *testing.T) {
	t.Parallel()
	env := newQuotaEnv(t, map[string]string{
		wsconfig.ItemAgentQuotaContinuation + ".claude": "auto",
	}, 0)
	id := env.createLead(BackendClaude)
	if _, err := env.runner.Send(id, "initial"); err != nil {
		t.Fatal(err)
	}
	p := env.backend.proc(t, 0)
	first := p.nextSend(t)
	p.events <- Event{TurnStart: true, TurnID: first.TurnID}
	p.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "limit", ResetsAt: env.currentNow().Add(5 * time.Minute).UnixMilli()}, TurnID: first.TurnID}
	p.events <- Event{TurnEnd: true, TurnError: "limit", TurnID: first.TurnID}
	env.waitIdle(id)

	c := env.runner.conv(id)
	wsKey := env.recordOf(id).WSKey
	// Deliver a mailbox message through fakeMail -> Watch -> signalMail -> mailChanged.
	// Also set quotaPendingFire to verify kick() falls through to kickInput()
	// instead of stranding the mail.
	c.do(func() { c.quotaPendingFire = true })
	env.mail.mu.Lock()
	env.mail.queued[wsKey] = append(env.mail.queued[wsKey], ClaimedMail{Text: "mail from peer lead"})
	watch := env.mail.watches[wsKey]
	env.mail.mu.Unlock()
	if watch == nil {
		t.Fatalf("expected mail watch registered for %q", wsKey)
	}
	watch()

	second := p.nextSend(t)
	if !strings.Contains(second.Text, "mail from peer lead") {
		t.Fatalf("expected mail turn delivered, got %q", second.Text)
	}
	if strings.Contains(second.Text, "[system]") {
		t.Fatalf("continuation prompt must not be injected with mail: %q", second.Text)
	}
	env.quiesce(id)
	if st, _ := env.runner.Get(id); st.QuotaContinuation != nil {
		t.Fatalf("QuotaContinuation after mailChanged = %+v, want nil", st.QuotaContinuation)
	}
	if host := env.hostOf(id); host != nil && host.QuotaContinuation != nil {
		t.Fatalf("Host.QuotaContinuation after mailChanged = %+v, want nil", host.QuotaContinuation)
	}
}

func TestQuotaContinuationHasPendingKickForStartForPublication(t *testing.T) {
	t.Parallel()
	env := newQuotaEnv(t, map[string]string{
		wsconfig.ItemAgentQuotaContinuation + ".claude": "auto",
	}, 0)
	id := env.createLead(BackendClaude)
	if _, err := env.runner.Send(id, "initial"); err != nil {
		t.Fatal(err)
	}
	p := env.backend.proc(t, 0)
	first := p.nextSend(t)
	p.events <- Event{TurnStart: true, TurnID: first.TurnID}
	p.events <- Event{Alert: &wslive.Notice{Kind: wslive.NoticeUsageLimit, Text: "limit", ResetsAt: env.currentNow().Add(5 * time.Minute).UnixMilli()}, TurnID: first.TurnID}
	p.events <- Event{TurnEnd: true, TurnError: "limit", TurnID: first.TurnID}
	env.waitIdle(id)

	env.runner.Close()
	env.runner = nil
	env.advance(10 * time.Minute)
	env.timers = &leverTimers{}
	serving := make(chan struct{})
	env.startRunner(0, serving)
	eventually(t, "re-armed timer on StartForPublication", func() bool {
		n, _ := env.timers.counts()
		return n == 1
	})
	env.timers.fire(t, 0)
	env.quiesce(id)

	c := env.runner.conv(id)
	var pending bool
	c.do(func() {
		pending = c.quotaPendingFire && c.hasPendingKick()
	})
	if !pending {
		t.Fatalf("expected hasPendingKick() == true when quotaPendingFire is set before publication")
	}
	close(serving)
	p2 := env.backend.proc(t, 1)
	p2.nextSend(t)
}
