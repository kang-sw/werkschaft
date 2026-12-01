package wsdashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestNormalizeCompanionCommand(t *testing.T) {
	if _, ok := normalizeCompanionCommand(CompanionCommand{Quip: "hi"}); ok {
		t.Fatal("a command without a session must be dropped")
	}
	long := strings.Repeat("가", CompanionQuipMaxRunes+9)
	got, ok := normalizeCompanionCommand(CompanionCommand{
		SessionID: "s", Expression: strings.Repeat("x", companionCommandIDLimit+1), Gesture: "wave", Quip: long, TTLms: 90000,
	})
	if !ok || got.TTLms != CompanionCommandMaxTTL || got.Expression != "" || got.Gesture != "wave" ||
		len([]rune(got.Quip)) != CompanionQuipMaxRunes {
		t.Fatalf("normalize = %+v", got)
	}
	if got, _ := normalizeCompanionCommand(CompanionCommand{SessionID: "s"}); got.TTLms != CompanionCommandMinTTL {
		t.Fatalf("zero TTL clamps to the minimum, got %d", got.TTLms)
	}
}

func TestCompanionCommandReachesOnlyRailStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("repeated SSE settling windows")
	}

	f := startPageFixture(t)
	// A command published before a stream connects is never replayed.
	f.d.PublishCompanionCommand(CompanionCommand{SessionID: "livesession", Quip: "stale"})
	rail := openSSE(t, f.base+"/rail/events")
	page := openSSE(t, f.base+"/s/livesession/events")
	commands := func(events <-chan sseEvent) []CompanionCommand {
		t.Helper()
		all, _ := collect(events)
		var out []CompanionCommand
		for _, e := range all {
			if e.name != companionCommandEvent {
				continue
			}
			var cmd CompanionCommand
			if err := json.Unmarshal([]byte(e.data), &cmd); err != nil {
				t.Fatalf("bad command payload %q: %v", e.data, err)
			}
			out = append(out, cmd)
		}
		return out
	}
	if got := commands(rail); len(got) != 0 {
		t.Fatalf("a stale command was replayed on connect: %+v", got)
	}
	commands(page)

	if !f.d.PublishCompanionCommand(CompanionCommand{SessionID: "livesession", Expression: "happy", Quip: "<b>ok</b>", TTLms: 4000}) {
		t.Fatal("publish refused")
	}
	got := commands(rail)
	if len(got) != 1 {
		t.Fatalf("rail commands = %+v, want 1 command", got)
	}
	if got[0].Seq <= 0 || got[0].Epoch == "" {
		t.Fatalf("rail command missing monotonic seq or daemon epoch: %+v", got[0])
	}
	if got[0].Mood == nil || got[0].Mood.Label == "" {
		t.Fatalf("rail command missing additive Soul mood payload: %+v", got[0])
	}
	want := CompanionCommand{Epoch: got[0].Epoch, Seq: got[0].Seq, SessionID: "livesession", Expression: "happy", Quip: "<b>ok</b>", Mood: got[0].Mood, TTLms: 4000}
	if got[0] != want {
		t.Fatalf("rail commands = %+v, want [%+v]", got, want)
	}
	if got := commands(page); len(got) != 0 {
		t.Fatalf("a session page stream received director commands: %+v", got)
	}
}

func TestCompanionSameBinaryRestartMintsDistinctEpoch(t *testing.T) {
	publish := func() (CompanionCommand, CompanionBrainStateEvent, CompanionBrainInfo) {
		d := &Daemon{}
		d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
			return CompanionBrainInfo{ReplyID: "brain-1", Ready: true}, nil
		})
		if !d.PublishCompanionCommand(CompanionCommand{SessionID: "*", Gesture: "phone_pickup", TTLms: 3000}) {
			t.Fatal("PublishCompanionCommand returned false")
		}
		_, rawCmd, _ := d.companionCommands.current()
		var cmd CompanionCommand
		if err := json.Unmarshal(rawCmd, &cmd); err != nil {
			t.Fatalf("unmarshal command: %v", err)
		}
		if seq := d.PublishCompanionBrainState(companionTriggerBrainWorkStart, "brain-1"); seq != 1 {
			t.Fatalf("first brain state seq = %d, want 1", seq)
		}
		_, rawStates, _ := d.companionBrainStates.since(0)
		if len(rawStates) != 1 {
			t.Fatalf("brain state count = %d, want 1", len(rawStates))
		}
		var state CompanionBrainStateEvent
		if err := json.Unmarshal(rawStates[0], &state); err != nil {
			t.Fatalf("unmarshal brain state: %v", err)
		}
		mux := http.NewServeMux()
		d.registerCompanionBrainRoute(mux)
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4321"+companionBrainRoute, nil)
		req.RemoteAddr = "127.0.0.1:4321"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("brain route status = %d", rec.Code)
		}
		var info CompanionBrainInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatalf("unmarshal brain info: %v", err)
		}
		return cmd, state, info
	}

	cmd1, st1, info1 := publish()
	cmd2, st2, info2 := publish()

	if cmd1.Epoch == "" || cmd2.Epoch == "" {
		t.Fatalf("missing daemon epoch: d1=%q d2=%q", cmd1.Epoch, cmd2.Epoch)
	}
	if cmd1.Epoch != st1.Epoch || cmd1.Epoch != info1.Epoch {
		t.Fatalf("d1 epoch mismatch across surfaces: cmd=%q state=%q info=%q", cmd1.Epoch, st1.Epoch, info1.Epoch)
	}
	if cmd2.Epoch != st2.Epoch || cmd2.Epoch != info2.Epoch {
		t.Fatalf("d2 epoch mismatch across surfaces: cmd=%q state=%q info=%q", cmd2.Epoch, st2.Epoch, info2.Epoch)
	}
	if cmd1.Epoch == cmd2.Epoch {
		t.Fatalf("restarted daemon reused epoch %q", cmd1.Epoch)
	}
	if cmd1.Seq != 1 || cmd2.Seq != 1 || st1.Seq != 1 || st2.Seq != 1 {
		t.Fatalf("expected seq=1 on fresh daemon instances: cmd=(%d,%d) state=(%d,%d)", cmd1.Seq, cmd2.Seq, st1.Seq, st2.Seq)
	}
}

type pausedCompanionFlush struct {
	http.ResponseWriter
	resume <-chan struct{}
	paused bool
}

func (w *pausedCompanionFlush) Flush() {
	w.ResponseWriter.(http.Flusher).Flush()
	if !w.paused {
		w.paused = true
		<-w.resume
	}
}

func TestCompanionCommandRailDrainsSlowStream(t *testing.T) {
	f := startPageFixture(t)
	d := f.d
	resume := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.handleRailEvents(&pausedCompanionFlush{ResponseWriter: w, resume: resume}, r)
	}))
	t.Cleanup(slow.Close)
	defer func() {
		select {
		case <-resume:
		default:
			close(resume)
		}
	}()
	publish := func(quip, gesture string) {
		t.Helper()
		if !d.PublishCompanionCommand(CompanionCommand{SessionID: "*", Quip: quip, Gesture: gesture, Source: "puppeteer"}) {
			t.Fatal("command refused")
		}
	}
	read := func(events <-chan sseEvent) CompanionCommand {
		t.Helper()
		timeout := time.NewTimer(5 * time.Second)
		defer timeout.Stop()
		for {
			select {
			case event, ok := <-events:
				if !ok {
					t.Fatal("rail stream closed")
				}
				if event.name != companionCommandEvent {
					continue
				}
				var cmd CompanionCommand
				if err := json.Unmarshal([]byte(event.data), &cmd); err != nil {
					t.Fatal(err)
				}
				return cmd
			case <-timeout.C:
				t.Fatal("missing companion command")
			}
		}
	}
	publish("before connect", "")
	slowEvents := openSSE(t, slow.URL)
	fastEvents := openSSE(t, f.base+"/rail/events")
	publish("mixed", "wave")
	publish("", "phone_pickup")

	check := func(events <-chan sseEvent) {
		t.Helper()
		for i, want := range []struct{ quip, gesture string }{{"mixed", "wave"}, {"", "phone_pickup"}} {
			cmd := read(events)
			if cmd.Seq != int64(i+2) || cmd.Quip != want.quip || cmd.Gesture != want.gesture ||
				cmd.Epoch != d.companionEpoch() || cmd.Source != "puppeteer" {
				t.Fatalf("command %d = %+v", i, cmd)
			}
		}
		extras, _ := collect(events)
		for _, extra := range extras {
			if extra.name == companionCommandEvent {
				t.Fatalf("unexpected extra command: %+v", extra)
			}
		}
	}
	check(fastEvents)
	close(resume)
	check(slowEvents)
}
