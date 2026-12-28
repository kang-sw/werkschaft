package wsdashboard

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// actionBoardSource admits the one board token it currently holds.
type actionBoardSource struct {
	SessionSource
	token *atomic.Value
}

func (s actionBoardSource) LockBoardIncarnation(_ Registration, token string) (func(), bool) {
	return func() {}, token == s.token.Load().(string)
}

func (s actionBoardSource) ReadPage(reg Registration) (PageContent, bool, error) {
	return s.SessionSource.(PageSource).ReadPage(reg)
}

func stagedActionFixture(t *testing.T, token string, options ...func(*DaemonOptions)) (*pageFixture, *atomic.Value) {
	t.Helper()
	current := &atomic.Value{}
	current.Store(token)
	f := startPageFixture(t, append(options, func(o *DaemonOptions) {
		o.Sessions = actionBoardSource{SessionSource: o.Sessions, token: current}
	})...)
	return f, current
}

// hostedActionFixture is stagedActionFixture with a hosted Lead behind host,
// the session the router takes sends from.
func hostedActionFixture(t *testing.T, host AgentHost) *pageFixture {
	t.Helper()
	f, _ := stagedActionFixture(t, "board-1", func(o *DaemonOptions) { o.Agents = host })
	reg, err := ReadRegistration(f.dir, "livesession")
	if err != nil {
		t.Fatal(err)
	}
	reg.Hosted = true
	if err := WriteRegistration(f.dir, reg); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	wstestutil.Wait(t, "the hosted registration", func() (bool, string) {
		s, _ := f.d.Index().Session("livesession")
		return s.Hosted, "not hosted"
	})
	return f
}

func (f *pageFixture) post(t *testing.T, route, body string) (int, string) {
	t.Helper()
	code, _, raw := postJSON(t, f.base+"/s/livesession/"+route, f.base, body)
	return code, strings.TrimSpace(raw)
}

func stagedStamp(topic string, on bool, token string) []wsinbox.StagedAction {
	return []wsinbox.StagedAction{{Kind: wsinbox.ActionTopicRubberStamp, Topic: topic, On: &on, Incarnation: token}}
}

const stampOn = `"stagedActions":[{"kind":"topic_rubber_stamp","topic":"plan","on":true}]`

// The board an action applies to is the one the whole send was admitted
// against, through cancel, resend, steer and interrupt.
func TestStagedActionSendCarriesAdmittedBoard(t *testing.T) {
	f, _ := stagedActionFixture(t, "board-1")
	forged := `{"boardIncarnation":"board-1","stagedActions":[{"kind":"topic_rubber_stamp","topic":"plan","on":true,"incarnation":"forged"}]}`
	want := stagedStamp("plan", true, "board-1")
	id, _ := f.send(t, forged)
	held := f.held(t)
	if len(held) != 1 || held[0].Entry.Steer || !reflect.DeepEqual(held[0].Entry.StagedActions, want) {
		t.Fatalf("held %+v", held)
	}
	if got := inboxBody(t, held[0].Entry); got != want[0].RequestLine() {
		t.Fatalf("action-only body %q", got)
	}
	if views := heldViews(held, "", "livesession"); len(views) != 1 || !reflect.DeepEqual(views[0].StagedActions, want) {
		t.Fatalf("held view %+v", views)
	}

	code, raw := f.post(t, "cancel", `{"id":"`+id+`"}`)
	var back map[string]json.RawMessage
	var actions []wsinbox.StagedAction
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &back) != nil || json.Unmarshal(back["stagedActions"], &actions) != nil || !reflect.DeepEqual(actions, want) {
		t.Fatalf("cancel = %d %s", code, raw)
	}
	id, _ = f.send(t, `{"boardIncarnation":"board-1","text":"go","stagedActions":`+string(back["stagedActions"])+`}`)
	if code, raw = f.post(t, "steer", `{"id":"`+id+`"}`); code != http.StatusOK {
		t.Fatalf("steer = %d %s", code, raw)
	}
	held = f.held(t)
	if len(held) != 1 || !held[0].Entry.Steer || !reflect.DeepEqual(held[0].Entry.StagedActions, want) {
		t.Fatalf("held after steer %+v", held)
	}

	code, raw = f.post(t, "interrupt", `{}`)
	var stopped struct {
		Held []struct {
			StagedActions []wsinbox.StagedAction `json:"stagedActions"`
		} `json:"held"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(raw), &stopped) != nil || len(stopped.Held) != 1 || !reflect.DeepEqual(stopped.Held[0].StagedActions, want) {
		t.Fatalf("interrupt = %d %s", code, raw)
	}
}

func TestStagedActionSendAsSteer(t *testing.T) {
	f, _ := stagedActionFixture(t, "board-1")
	f.send(t, `{"boardIncarnation":"board-1","text":"now","steer":true,`+stampOn+`}`)
	held := f.held(t)
	if len(held) != 1 || !held[0].Entry.Steer || !reflect.DeepEqual(held[0].Entry.StagedActions, stagedStamp("plan", true, "board-1")) {
		t.Fatalf("held %+v", held)
	}
}

func TestStagedActionSendRefusals(t *testing.T) {
	f, _ := stagedActionFixture(t, "board-1")
	action := func(fields string) string {
		return `{"boardIncarnation":"board-1","text":"go","stagedActions":[{` + fields + `}]}`
	}
	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"no board":       {`{"text":"go",` + stampOn + `}`, http.StatusBadRequest},
		"null board":     {`{"text":"go","boardIncarnation":null,` + stampOn + `}`, http.StatusBadRequest},
		"stale board":    {`{"text":"go","boardIncarnation":"board-0",` + stampOn + `}`, http.StatusConflict},
		"empty board":    {`{"text":"go","boardIncarnation":"",` + stampOn + `}`, http.StatusConflict},
		"unknown kind":   {action(`"kind":"topic_delete","topic":"plan","on":true`), http.StatusBadRequest},
		"no topic":       {action(`"kind":"topic_rubber_stamp","on":true`), http.StatusBadRequest},
		"no state":       {action(`"kind":"topic_rubber_stamp","topic":"plan"`), http.StatusBadRequest},
		"wrong type":     {action(`"kind":"topic_rubber_stamp","topic":"plan","on":"yes"`), http.StatusBadRequest},
		"multiline name": {action(`"kind":"topic_rubber_stamp","topic":"a\nb","on":true`), http.StatusBadRequest},
		"command":        {`{"boardIncarnation":"board-1","command":"compact",` + stampOn + `}`, http.StatusBadRequest},
	} {
		if code, raw := f.post(t, "message", tc.body); code != tc.want {
			t.Errorf("%s = %d %s, want %d", name, code, raw, tc.want)
		}
	}
	if held := f.held(t); len(held) != 0 {
		t.Fatalf("a refused send is held: %+v", held)
	}
}

// A board written before incarnations existed has the empty token.
func TestStagedActionAcceptsEmptyBoardToken(t *testing.T) {
	f, _ := stagedActionFixture(t, "")
	f.send(t, `{"boardIncarnation":"",`+stampOn+`}`)
	if held := f.held(t); len(held) != 1 || !reflect.DeepEqual(held[0].Entry.StagedActions, stagedStamp("plan", true, "")) {
		t.Fatalf("held %+v", held)
	}
}

// A held action never moves to the board that replaced its own, whatever
// token the steering page sends.
func TestStagedActionSteerKeepsItsBoard(t *testing.T) {
	f, current := stagedActionFixture(t, "board-1")
	id, _ := f.send(t, `{"boardIncarnation":"board-1",`+stampOn+`}`)
	if code, raw := f.post(t, "steer", `{"id":"`+id+`","boardIncarnation":"board-2"}`); code != http.StatusConflict {
		t.Fatalf("steer with another token = %d %s", code, raw)
	}
	current.Store("board-2")
	for _, token := range []string{"", `"boardIncarnation":"board-1"`, `"boardIncarnation":"board-2"`} {
		one := `{"id":"` + id + `"}`
		if token != "" {
			one = `{"id":"` + id + `",` + token + `}`
		}
		for route, body := range map[string]string{"steer": one, "steer-all": "{" + token + "}"} {
			if code, raw := f.post(t, route, body); code != http.StatusConflict || raw != "board-replaced" {
				t.Errorf("%s with %q = %d %s", route, token, code, raw)
			}
		}
	}
	if held := f.held(t); len(held) != 1 || held[0].ID() != id || held[0].Entry.Steer {
		t.Fatalf("held after refused steers %+v", held)
	}
	if code, raw := f.post(t, "cancel", `{"id":"`+id+`"}`); code != http.StatusOK {
		t.Fatalf("cancel of a stale action = %d %s", code, raw)
	}

	f.send(t, `{"boardIncarnation":"board-2",`+stampOn+`}`)
	f.send(t, `{"text":"plain"}`)
	if code, raw := f.post(t, "steer-all", `{}`); code != http.StatusOK {
		t.Fatalf("steer-all on the current board = %d %s", code, raw)
	}
	held := f.held(t)
	if len(held) != 2 || !held[0].Entry.Steer || !held[1].Entry.Steer {
		t.Fatalf("held after steer-all %+v", held)
	}
}

// A page that opted into the router sends an action to the Lead unclassified,
// and a busy Lead gets it as an ordinary held message.
func TestStagedActionBypassesRouter(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		steered     bool
	}{
		{"send", "", false},
		{"direct Lead", `,"direct_lead":true`, false},
		{"explicit steer", `,"steer":true`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &leadHTTPHost{routerHTTPHost: &routerHTTPHost{accept: true, canSteer: true}, verdict: true}
			f := hostedActionFixture(t, h)
			res := routerPost(f.d, `{"text":"Where is the index?","boardIncarnation":"board-1",`+stampOn+tc.extra+`}`)
			var ack struct {
				Steered bool `json:"steered"`
				Routed  bool `json:"routed"`
			}
			if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &ack) != nil || ack.Steered != tc.steered || ack.Routed {
				t.Fatalf("send %d %s", res.Code, res.Body)
			}
			if h.classified.Load() != 0 || len(h.steerArgs) != 0 || h.admissions != 0 || h.starts != 0 {
				t.Fatalf("router saw the action: classified=%d steer=%v admissions=%d starts=%d", h.classified.Load(), h.steerArgs, h.admissions, h.starts)
			}
			if held := f.held(t); len(held) != 1 || held[0].Entry.Steer != tc.steered || len(held[0].Entry.StagedActions) != 1 {
				t.Fatalf("held %+v", held)
			}
		})
	}
}

// Even a candidate that already has a verdict commits as an ordinary message.
func TestStagedActionIgnoresRouteVerdict(t *testing.T) {
	for name, target := range map[string]func(*leadHTTPHost) PageRoute{
		"lead":   func(h *leadHTTPHost) PageRoute { return leadHTTPRoute{h} },
		"worker": func(h *leadHTTPHost) PageRoute { return routerHTTPRoute{h.routerHTTPHost} },
	} {
		t.Run(name, func(t *testing.T) {
			h := &leadHTTPHost{routerHTTPHost: &routerHTTPHost{accept: true, canSteer: true}, verdict: true}
			f := hostedActionFixture(t, h)
			dir := f.inbox("livesession")
			req, code, msg := decodeMessage([]byte(`{"text":"go","boardIncarnation":"",` + stampOn + `}`))
			if code != 0 {
				t.Fatalf("decode = %d %s", code, msg)
			}
			candidate := &pageMessageRoute{}
			if status, answer := f.d.stageRouterCandidate(dir, "livesession", &req, true, time.Now(), candidate); status != 0 {
				t.Fatalf("stage = %d %v", status, answer)
			}
			candidate.target = target(h)
			f.d.inboxMu.Lock()
			status, answer := f.d.commitPageMessage(dir, "livesession", req, candidate, time.Now())
			f.d.inboxMu.Unlock()
			if status != http.StatusOK || candidate.routed || len(h.steerArgs) != 0 || h.admissions != 0 {
				t.Fatalf("commit = %d %v routed=%v steer=%v admissions=%d", status, answer, candidate.routed, h.steerArgs, h.admissions)
			}
			if held := f.held(t); len(held) != 1 || held[0].Entry.Steer || len(held[0].Entry.StagedActions) != 1 {
				t.Fatalf("held %+v", held)
			}
		})
	}
}

// The daemon expands this command into text, so the entry's own command
// check would not see it.
func TestStagedActionRefusedWithExpandedCommand(t *testing.T) {
	d := &Daemon{}
	pack := &companionPack{info: companionPackInfo{ID: "avatar", Source: "local", Schema: companionPackVRMSchema}, manifest: []byte(`{"clips_v2":{"wave":"wave.clip2.json"}}`)}
	d.companionPacks.active.Store(&companionSnapshot{byID: map[string]*companionPack{"avatar": pack}})
	d.companionStudio.byReply = map[string]*companionStudioBinding{"studio": {session: CompanionStudioSession{PackID: "avatar", Cwd: "/pack/root"}}}
	for _, form := range []string{`"command":"optimize-avatar-animation","args":"calmer"`, `"text":"/optimize-avatar-animation calmer"`} {
		dir := t.TempDir()
		if status, answer := d.messageWrite(dir, "studio", []byte("{"+form+"}"), true, time.Now()); status != http.StatusOK {
			t.Fatalf("%s without actions = %d %v", form, status, answer)
		}
		status, answer := d.messageWrite(dir, "studio", []byte(`{"boardIncarnation":"",`+form+`,`+stampOn+`}`), true, time.Now())
		if status != http.StatusBadRequest || answer != errCommandStagedActions {
			t.Errorf("%s with actions = %d %v", form, status, answer)
		}
		if held, err := wsinbox.Held(dir); err != nil || len(held) != 1 {
			t.Errorf("%s: held %+v, %v", form, held, err)
		}
	}
}
