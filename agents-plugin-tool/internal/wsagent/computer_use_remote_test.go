package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wscomputeruse"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Secret-bearing profile members that must never reach a summary, State,
// or error text.
var computerUseRemoteSecrets = []string{"secret-identity", "secret-env-value", "secret-sync-cmd", "secret-user", "/secret/root"}

func computerUseRemoteFixture() map[string]wslockremote.Profile {
	return map[string]wslockremote.Profile{
		"desk": {
			Host: "desk.example", User: "secret-user", Port: 2222, IdentityFile: "/keys/secret-identity",
			RemoteRoot: "/secret/root", OSHint: "windows", RemoteEnv: map[string]string{"TOKEN": "secret-env-value"},
			SyncDriver: "external", SyncExternalCmd: "secret-sync-cmd",
		},
		"lab": {Host: "lab.example", RemoteRoot: "/secret/root", OSHint: "linux"},
	}
}

// setComputerUseRemoteProfiles writes exec.lock_profiles into the isolated
// global config only.
func setComputerUseRemoteProfiles(t *testing.T, cfg wsconfig.Options, profiles map[string]wslockremote.Profile) {
	t.Helper()
	resolver := wsconfig.NewResolver(cfg, nil, nil, nil)
	raw, err := json.Marshal(profiles)
	if err != nil {
		t.Fatal(err)
	}
	if err := resolver.Set(wslockremote.ProfilesConfigKey, string(raw), wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
}

func assertNoComputerUseRemoteSecret(t *testing.T, what, text string) {
	t.Helper()
	for _, secret := range computerUseRemoteSecrets {
		if strings.Contains(text, secret) {
			t.Fatalf("%s leaked %q: %s", what, secret, text)
		}
	}
}

func computerUseLocalPrepared(r *Runner) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.computerUsePrepared
}

func TestComputerUseRemoteResolveTargetFourWay(t *testing.T) {
	t.Parallel()
	none := Record{Lead: true}
	local := Record{Lead: true, ComputerUseAccess: true}
	remote := Record{Lead: true, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"}
	both := Record{Lead: true, ComputerUseAccess: true, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"}
	unbound := Record{Lead: true, ComputerUseRemoteAccess: true}
	for _, tc := range []struct {
		name, target string
		rec          Record
		want, errSub string
	}{
		{"none omitted", "", none, "", "local or remote desktop control"},
		{"none local", "local", none, "", "local desktop control is turned off"},
		{"none remote", "remote", none, "", "remote desktop control is turned off"},
		{"local omitted", "", local, "local", ""},
		{"local local", "local", local, "local", ""},
		{"local remote", "remote", local, "", "only target: \"local\""},
		{"remote omitted", "", remote, "remote", ""},
		{"remote remote", "remote", remote, "remote", ""},
		{"remote local", "local", remote, "", "only target: \"remote\""},
		{"both omitted", "", both, "", "pass target: \"local\" or target: \"remote\" explicitly"},
		{"both local", "local", both, "local", ""},
		{"both remote", "remote", both, "remote", ""},
		{"bit without profile", "", unbound, "", "local or remote desktop control"},
		{"bit without profile remote", "remote", unbound, "", "remote desktop control is turned off"},
		{"invalid", "both", both, "", "must be \"local\" or \"remote\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.rec.ResolveComputerUseTarget(tc.target)
			if tc.errSub != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errSub) || got != "" {
					t.Fatalf("got %q err %v, want error containing %q", got, err, tc.errSub)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("got %q err %v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestComputerUseRemoteRecordRoundTripOldWriterAndHello(t *testing.T) {
	t.Parallel()
	var rec Record
	if err := json.Unmarshal([]byte(`{"id":"old","lead":true,"computer_use_access":true}`), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.ComputerUseRemoteAccess || rec.ComputerUseRemoteProfile != "" || rec.MCPComputerUseRemoteAccess {
		t.Fatal("legacy record opted into remote desktop control")
	}
	if err := json.Unmarshal([]byte(`{"id":"new","lead":true,"computer_use_remote_access":true,"computer_use_remote_profile":"desk","mcp_computer_use_remote_access":true}`), &rec); err != nil {
		t.Fatal(err)
	}
	rec.forgetMCP()
	if !rec.ComputerUseRemoteAccess || rec.ComputerUseRemoteProfile != "desk" || rec.MCPComputerUseRemoteAccess {
		t.Fatalf("forget changed desired remote state or retained snapshot: %+v", rec)
	}
	rec.ComputerUseRemoteAccess, rec.ComputerUseRemoteProfile = false, ""
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"computer_use_remote_access", "computer_use_remote_profile", "mcp_computer_use_remote_access"} {
		if strings.Contains(string(raw), `"`+key+`"`) {
			t.Fatalf("false %s not omitted: %s", key, raw)
		}
	}

	// An old writer (a Record without the additive members) preserves them
	// through its unknown-field overlay.
	original := Record{ReplyID: "lead", Lead: true, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk", MCPComputerUseRemoteAccess: true}
	raw, err = json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeOf(Record{})
	var fields []reflect.StructField
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		switch f.Name {
		case "ComputerUseRemoteAccess", "ComputerUseRemoteProfile", "MCPComputerUseRemoteAccess":
			continue
		}
		if f.IsExported() {
			fields = append(fields, f)
		}
	}
	legacy := reflect.New(reflect.StructOf(fields)).Interface()
	if err := json.Unmarshal(raw, legacy); err != nil {
		t.Fatal(err)
	}
	var unknown map[string]json.RawMessage
	if err := json.Unmarshal(raw, &unknown); err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		delete(unknown, stringTagName(f))
	}
	reflect.ValueOf(legacy).Elem().FieldByName("Label").SetString("old edit")
	known, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	var overlay map[string]json.RawMessage
	if err := json.Unmarshal(known, &overlay); err != nil {
		t.Fatal(err)
	}
	for key, value := range unknown {
		overlay[key] = value
	}
	out, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	var reopened Record
	if err := json.Unmarshal(out, &reopened); err != nil {
		t.Fatal(err)
	}
	if !reopened.ComputerUseRemoteAccess || reopened.ComputerUseRemoteProfile != "desk" || !reopened.MCPComputerUseRemoteAccess || reopened.Label != "old edit" {
		t.Fatalf("old writer lost additive remote state: %s", out)
	}

	var hello wsdashboard.ProxyHello
	if err := json.Unmarshal([]byte(`{"computer_use_remote_access":true,"ComputerUseRemoteAccess":true}`), &hello); err != nil {
		t.Fatal(err)
	}
	if hello.ComputerUseRemoteAccess {
		t.Fatal("wire hello forged trusted remote Computer Use discovery")
	}
	if raw, _ := json.Marshal(wsdashboard.ProxyHello{ComputerUseRemoteAccess: true}); strings.Contains(string(raw), "remote") {
		t.Fatalf("hello serialized the trusted remote bit: %s", raw)
	}
}

func TestComputerUseRemoteHTTPCreateAndLiveSettings(t *testing.T) {
	t.Parallel()
	h := permissionHarness(t)
	computerUseLocalOverride(t, h)
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	for _, create := range []string{"/agents/leads", "/agents/leads/permission"} {
		base := func() map[string]any {
			body := map[string]any{"root": h.root, "harness": BackendClaude}
			if create == "/agents/leads/permission" {
				body["permission_level"] = "workdir-write"
			}
			return body
		}
		for _, bad := range []struct {
			name   string
			fields map[string]any
			sub    string
		}{
			{"missing profile", map[string]any{"computer_use_remote_access": true}, "requires computer_use_remote_profile"},
			{"unknown profile", map[string]any{"computer_use_remote_access": true, "computer_use_remote_profile": "ghost"}, "not a configured"},
			{"profile alone", map[string]any{"computer_use_remote_profile": "desk"}, "must be sent together"},
			{"null bit", map[string]any{"computer_use_remote_access": nil, "computer_use_remote_profile": "desk"}, ""},
			{"null profile", map[string]any{"computer_use_remote_access": true, "computer_use_remote_profile": nil}, ""},
			{"string bit", map[string]any{"computer_use_remote_access": "yes", "computer_use_remote_profile": "desk"}, ""},
			{"with local on", map[string]any{"computer_use_access": true, "computer_use_remote_access": true, "computer_use_remote_profile": "ghost"}, "not a configured"},
		} {
			body := base()
			for k, v := range bad.fields {
				body[k] = v
			}
			res := h.route(localBrowser, http.MethodPost, create, body)
			if res.status != http.StatusBadRequest || !strings.Contains(string(res.body), bad.sub) {
				t.Fatalf("%s %s: %d %s", create, bad.name, res.status, res.body)
			}
			assertNoComputerUseRemoteSecret(t, "create error", string(res.body))
		}
		body := base()
		body["computer_use_remote_access"], body["computer_use_remote_profile"] = true, "desk"
		res := h.route(localBrowser, http.MethodPost, create, body)
		if res.status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", create, res.status, res.body)
		}
		st := decodeState(t, res)
		if st.ComputerUseAccess || !st.ComputerUseRemoteAccess || st.ComputerUseRemoteProfile != "desk" || !st.ComputerUseRemoteAccessEffective {
			t.Fatalf("create remote flags: %+v", st)
		}
		assertNoComputerUseRemoteSecret(t, "state", string(res.body))
		if refusal := h.runner.ComputerUseAccessRefusal(st.ID); refusal != "" {
			t.Fatalf("remote-only grant refused: %s", refusal)
		}
		if create == "/agents/leads" && computerUseLocalPrepared(h.runner) {
			// Only the first create precedes every local opt-in below.
			t.Fatal("remote-only create prepared local gotto-hando")
		}
		for _, setting := range []string{"settings", "settings/permission"} {
			post := func(fields map[string]any) reply {
				body := map[string]any{}
				if setting == "settings/permission" {
					body["permission_level"] = "workdir-write"
				}
				for k, v := range fields {
					body[k] = v
				}
				return h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/"+setting, body)
			}
			if res := post(map[string]any{"computer_use_access": true}); res.status != http.StatusOK {
				t.Fatalf("%s local on: %d %s", setting, res.status, res.body)
			}
			for _, bad := range []map[string]any{
				{"computer_use_remote_profile": "lab"},
				{"computer_use_access": false, "computer_use_remote_access": true, "computer_use_remote_profile": "ghost"},
				{"computer_use_access": false, "computer_use_remote_access": true},
				{"computer_use_access": false, "computer_use_remote_access": nil},
				{"computer_use_remote_access": true, "computer_use_remote_profile": nil},
			} {
				if res := post(bad); res.status != http.StatusBadRequest {
					t.Fatalf("%s %v: %d %s", setting, bad, res.status, res.body)
				}
				got := h.record(st.ID)
				if !got.ComputerUseAccess || !got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "desk" {
					t.Fatalf("%s %v mutated before validation: %+v", setting, bad, got)
				}
			}
			res := post(map[string]any{"computer_use_remote_access": true, "computer_use_remote_profile": "lab"})
			if res.status != http.StatusOK {
				t.Fatalf("%s change profile: %d %s", setting, res.status, res.body)
			}
			if got := decodeState(t, res); !got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "lab" || !got.ComputerUseAccess {
				t.Fatalf("%s change profile state: %+v", setting, got)
			}
			res = post(map[string]any{"computer_use_remote_access": false})
			if res.status != http.StatusOK {
				t.Fatalf("%s remote off: %d %s", setting, res.status, res.body)
			}
			if got := decodeState(t, res); got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "" || !got.ComputerUseAccess {
				t.Fatalf("%s remote off state: %+v", setting, got)
			}
			if got := h.record(st.ID); got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "" {
				t.Fatalf("%s remote off kept profile: %+v", setting, got)
			}
			// false with a profile still clears it.
			if res := post(map[string]any{"computer_use_remote_access": false, "computer_use_remote_profile": "lab"}); res.status != http.StatusOK || h.record(st.ID).ComputerUseRemoteProfile != "" {
				t.Fatalf("%s false+profile: %d %s", setting, res.status, res.body)
			}
			res = post(map[string]any{"computer_use_access": false, "computer_use_remote_access": true, "computer_use_remote_profile": "desk"})
			if res.status != http.StatusOK {
				t.Fatalf("%s combined: %d %s", setting, res.status, res.body)
			}
			if got := decodeState(t, res); got.ComputerUseAccess || !got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "desk" {
				t.Fatalf("%s combined state: %+v", setting, got)
			}
		}
	}
}

func TestComputerUseRemoteChildAndCompanionRefused(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	computerUseLocalOverride(t, h)
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	parent := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"})
	spawned, err := h.runner.AgentSpawn(h.caller(parent), AgentSpawnRequest{Prompt: "child", Tier: "claude.small", Authority: "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	id := agentID(spawned.Address)
	rec, ok := h.runner.recordOf(id)
	if !ok || rec.ComputerUseRemoteAccess || rec.ComputerUseRemoteProfile != "" || rec.MCPComputerUseRemoteAccess {
		t.Fatalf("child inherited remote desktop control: %+v", rec)
	}
	for _, suffix := range []string{"settings", "settings/permission"} {
		res := h.route(localBrowser, http.MethodPost, "/agents/"+id+"/"+suffix, map[string]any{"permission_level": "read-only", "computer_use_remote_access": true, "computer_use_remote_profile": "desk"})
		if res.status != http.StatusForbidden {
			t.Fatalf("child %s: %d %s", suffix, res.status, res.body)
		}
	}
	if _, err := h.runner.SetComputerUseRemoteAccess(id, true, "desk"); err == nil {
		t.Fatal("public remote setter accepted child")
	}
	c := h.runner.conv(id)
	c.do(func() {
		c.update(func(rec *Record) { rec.ComputerUseRemoteAccess, rec.ComputerUseRemoteProfile = true, "desk" })
	})
	if refusal := h.runner.ComputerUseAccessRefusal(id); !strings.Contains(refusal, "top-level") {
		t.Fatalf("child refusal: %s", refusal)
	}
	if _, err := h.runner.RunComputerUseTarget(context.Background(), id, "remote", "", []string{"--help"}, false); err == nil || !strings.Contains(err.Error(), "top-level") {
		t.Fatalf("child remote run: %v", err)
	}
	if got := h.state(id); got.ComputerUseRemoteAccess || got.ComputerUseRemoteAccessEffective {
		t.Fatalf("child projected remote capability: %+v", got)
	}
	// A companion never receives the grant, even with an unvalidated profile.
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{CompanionRole: companionRoleWork, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "ghost"})
	if err != nil {
		t.Fatalf("companion create: %v", err)
	}
	if got := h.record(st.ID); got.ComputerUseRemoteAccess || got.ComputerUseRemoteProfile != "" {
		t.Fatalf("companion got remote grant: %+v", got)
	}
	res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"computer_use_remote_access": true, "computer_use_remote_profile": "desk"})
	if res.status != http.StatusForbidden {
		t.Fatalf("companion settings: %d %s", res.status, res.body)
	}
}

func TestComputerUseRemoteRoutingWithoutLocalPreparation(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	computerUseLocalOverride(t, h)
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"})
	if refusal := h.runner.ComputerUseAccessRefusal(st.ID); refusal != "" {
		t.Fatalf("remote-only refusal: %s", refusal)
	}
	// The remote-only argument rule proves the call reached the remote path
	// without spawning ssh or resolving a local executable.
	remoteOnly := []string{"local", "--delay", "1", "--delay", "2", "click"}
	ctx := context.Background()
	for _, target := range []string{"", "remote"} {
		if _, err := h.runner.RunComputerUseTarget(ctx, st.ID, target, "", remoteOnly, false); err == nil || !strings.Contains(err.Error(), "accepts one --delay") {
			t.Fatalf("target %q routing: %v", target, err)
		}
	}
	if _, err := h.runner.RunComputerUse(ctx, st.ID, remoteOnly, true); err == nil || !strings.Contains(err.Error(), "accepts one --delay") {
		t.Fatalf("omitted target routing: %v", err)
	}
	if _, err := h.runner.RunComputerUseTarget(ctx, st.ID, "remote", "desk", remoteOnly, false); err == nil || !strings.Contains(err.Error(), "accepts one --delay") {
		t.Fatalf("pinned profile routing: %v", err)
	}
	if _, err := h.runner.RunComputerUseTarget(ctx, st.ID, "remote", "lab", remoteOnly, false); err == nil || !strings.Contains(err.Error(), "profile changed") {
		t.Fatalf("stale pinned profile: %v", err)
	}
	if _, err := h.runner.RunComputerUseTarget(ctx, st.ID, "local", "", []string{"--help"}, false); err == nil || !strings.Contains(err.Error(), "local desktop control is turned off") {
		t.Fatalf("local target with local off: %v", err)
	}
	if computerUseLocalPrepared(h.runner) {
		t.Fatal("remote calls prepared local gotto-hando")
	}
	if _, err := h.runner.SetComputerUseAccess(st.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := h.runner.RunComputerUseTarget(ctx, st.ID, "", "", remoteOnly, false); err == nil || !strings.Contains(err.Error(), "explicitly") {
		t.Fatalf("both on omitted: %v", err)
	}
	if _, err := h.runner.RunComputerUseTarget(ctx, st.ID, "remote", "", remoteOnly, false); err == nil || !strings.Contains(err.Error(), "accepts one --delay") {
		t.Fatalf("both on explicit remote: %v", err)
	}
}

// blockingAuthorize holds the first admission check until released, then
// refuses later checks with errAuthorizeSentinel so nothing executes.
type blockingAuthorize struct {
	n                atomic.Int32
	entered, release chan struct{}
}

var errAuthorizeSentinel = errors.New("test sentinel: second admission check")

func newBlockingAuthorize() *blockingAuthorize {
	return &blockingAuthorize{entered: make(chan struct{}), release: make(chan struct{})}
}

func (b *blockingAuthorize) authorize() error {
	if b.n.Add(1) == 1 {
		close(b.entered)
		<-b.release
		return nil
	}
	return errAuthorizeSentinel
}

func TestComputerUseRemoteLiveRevocationSplit(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip("remote manager path requires an ssh client on PATH (never executed here)")
	}
	h, _ := agentLeadHarness(t)
	computerUseLocalOverride(t, h)
	profiles := computerUseRemoteFixture()
	setComputerUseRemoteProfiles(t, h.opts.Config, profiles)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", ComputerUseAccess: true, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"})
	start := func(remote bool) (*blockingAuthorize, <-chan error) {
		b := newBlockingAuthorize()
		req := wscomputeruse.Request{ConversationID: st.ID, WorkDir: h.root, StateRoot: h.runner.opts.Dir, Args: []string{"--help"}, Authorize: b.authorize}
		if remote {
			req.Remote = &wscomputeruse.RemoteTarget{Name: "desk", Profile: profiles["desk"]}
		}
		done := make(chan error, 1)
		go func() {
			_, err := h.runner.computerUse.Run(context.Background(), req)
			done <- err
		}()
		if err, early := wstestutil.WaitSignalOr(t, "first admission check", b.entered, done); early {
			t.Fatalf("call finished before admission: %v", err)
		}
		return b, done
	}
	finish := func(b *blockingAuthorize, done <-chan error) error {
		close(b.release)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			t.Fatal("call did not finish")
			return nil
		}
	}
	for _, tc := range []struct {
		name   string
		mutate func() error
	}{
		{"remote off", func() error { _, err := h.runner.SetComputerUseRemoteAccess(st.ID, false, ""); return err }},
		{"profile change", func() error { _, err := h.runner.SetComputerUseRemoteAccess(st.ID, true, "lab"); return err }},
	} {
		if _, err := h.runner.SetComputerUseRemoteAccess(st.ID, true, "desk"); err != nil {
			t.Fatal(err)
		}
		lb, ld := start(false)
		rb, rd := start(true)
		if err := tc.mutate(); err != nil {
			t.Fatal(err)
		}
		if err := finish(rb, rd); err == nil || !strings.Contains(err.Error(), "turned off or its profile changed") {
			t.Fatalf("%s: remote call not revoked: %v", tc.name, err)
		}
		if err := finish(lb, ld); !errors.Is(err, errAuthorizeSentinel) {
			t.Fatalf("%s: local call disturbed: %v", tc.name, err)
		}
	}
	// Re-setting the same binding never cancels.
	if _, err := h.runner.SetComputerUseRemoteAccess(st.ID, true, "desk"); err != nil {
		t.Fatal(err)
	}
	rb, rd := start(true)
	if _, err := h.runner.SetComputerUseRemoteAccess(st.ID, true, "desk"); err != nil {
		t.Fatal(err)
	}
	if err := finish(rb, rd); !errors.Is(err, errAuthorizeSentinel) {
		t.Fatalf("unchanged binding cancelled remote call: %v", err)
	}
	// Local OFF cancels only local calls.
	lb, ld := start(false)
	rb, rd = start(true)
	if _, err := h.runner.SetComputerUseAccess(st.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := finish(lb, ld); err == nil || !strings.Contains(err.Error(), "Computer Use access was turned off") {
		t.Fatalf("local call not revoked: %v", err)
	}
	if err := finish(rb, rd); !errors.Is(err, errAuthorizeSentinel) {
		t.Fatalf("remote call disturbed by local off: %v", err)
	}
}

func TestComputerUseRemoteAdmissionProfileDrift(t *testing.T) {
	t.Parallel()
	h, _ := agentLeadHarness(t)
	computerUseLocalOverride(t, h)
	profiles := computerUseRemoteFixture()
	setComputerUseRemoteProfiles(t, h.opts.Config, profiles)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "auto", ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"})
	dispatched, err := h.runner.computerUseRemoteProfile("desk")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetRemote, "desk", &dispatched); err != nil {
		t.Fatalf("unchanged admission: %v", err)
	}
	if err := h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetRemote, "lab", nil); err == nil || !strings.Contains(err.Error(), "profile changed") {
		t.Fatalf("other bound name: %v", err)
	}
	if err := h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetLocal, "", nil); err == nil || !strings.Contains(err.Error(), "local desktop control is turned off") {
		t.Fatalf("local admission with local off: %v", err)
	}
	for _, edit := range []func(p *wslockremote.Profile){
		func(p *wslockremote.Profile) { p.Host = "moved.example" },
		func(p *wslockremote.Profile) { p.IdentityFile = "/keys/secret-identity-2" },
		func(p *wslockremote.Profile) { p.KeepaliveSec = 7 },
	} {
		changed := computerUseRemoteFixture()
		p := changed["desk"]
		edit(&p)
		changed["desk"] = p
		setComputerUseRemoteProfiles(t, h.opts.Config, changed)
		err := h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetRemote, "desk", &dispatched)
		if err == nil || !strings.Contains(err.Error(), "connection settings") {
			t.Fatalf("connection drift admitted: %v", err)
		}
		assertNoComputerUseRemoteSecret(t, "drift error", err.Error())
	}
	// A tuning-only edit keeps admission valid.
	tuned := computerUseRemoteFixture()
	p := tuned["desk"]
	p.DefaultTimeoutSec = 99
	tuned["desk"] = p
	setComputerUseRemoteProfiles(t, h.opts.Config, tuned)
	if err := h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetRemote, "desk", &dispatched); err != nil {
		t.Fatalf("tuning edit refused: %v", err)
	}
	// Deleted profile: admission and dispatch refuse, naming only the profile.
	setComputerUseRemoteProfiles(t, h.opts.Config, map[string]wslockremote.Profile{"lab": profiles["lab"]})
	if err := h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetRemote, "desk", &dispatched); err == nil || !strings.Contains(err.Error(), "not a configured") {
		t.Fatalf("deleted profile admitted: %v", err)
	}
	_, err = h.runner.RunComputerUseTarget(context.Background(), st.ID, "remote", "", []string{"--help"}, false)
	if err == nil || !strings.Contains(err.Error(), "not a configured") {
		t.Fatalf("deleted profile dispatch: %v", err)
	}
	if !h.record(st.ID).ComputerUseRemoteAccess {
		t.Fatal("dispatch refusal rewrote the desired grant")
	}
	if _, err := h.runner.SetComputerUseRemoteAccess(st.ID, true, "desk"); err == nil || !strings.Contains(err.Error(), "not a configured") {
		t.Fatalf("setter accepted deleted profile: %v", err)
	}
	// No profiles at all.
	path, err := wsconfig.GlobalPath(h.opts.Config)
	if err != nil {
		t.Fatal(err)
	}
	writeOverrides(t, path, map[string]string{})
	if _, err := h.runner.SetComputerUseRemoteAccess(st.ID, true, "desk"); err == nil || !strings.Contains(err.Error(), "none is configured") {
		t.Fatalf("setter with no profiles: %v", err)
	}
	if got := h.runner.computerUseRemoteProfileSummaries(); got != nil {
		t.Fatalf("summaries without profiles: %+v", got)
	}
	// An unreadable value never echoes itself or the parser error.
	writeOverrides(t, path, map[string]string{wslockremote.ProfilesConfigKey: `{"desk":{"host":"secret-user@x","identity_file":`})
	err = h.runner.computerUseTargetRefusal(st.ID, ComputerUseTargetRemote, "desk", &dispatched)
	if err == nil || !strings.Contains(err.Error(), "cannot be read") {
		t.Fatalf("malformed config: %v", err)
	}
	assertNoComputerUseRemoteSecret(t, "malformed error", err.Error())
}

func TestComputerUseRemoteSummariesAreNonSecret(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	r := NewRunner(h.opts)
	got := r.computerUseRemoteProfileSummaries()
	want := []RemoteProfileSummary{{Name: "desk", Host: "desk.example", OS: "windows"}, {Name: "lab", Host: "lab.example", OS: "linux"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summaries = %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	assertNoComputerUseRemoteSecret(t, "summaries", string(raw))
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		for key := range row {
			if key != "name" && key != "host" && key != "os" {
				t.Fatalf("summary exposes %q: %s", key, raw)
			}
		}
	}
}

func TestComputerUseRemoteSnapshotRejoinAndLiveToggle(t *testing.T) {
	t.Parallel()
	h := cutoverHarness(t)
	computerUseLocalOverride(t, h)
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default", ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"})
	_, rec := leadLaunch(t, h, st.ID)
	h.quiesce(st.ID)
	if rec.MCPToken == "" || !rec.MCPComputerUseRemoteAccess || rec.MCPComputerUseAccess {
		t.Fatalf("launch snapshot: %+v", rec)
	}
	if computerUseLocalPrepared(h.runner) {
		t.Fatal("remote-only launch prepared local gotto-hando")
	}
	hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken)
	if !ok || !hello.ComputerUseRemoteAccess || hello.ComputerUseAccess {
		t.Fatalf("launch hello: %+v ok=%v", hello, ok)
	}
	res := h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/settings", map[string]any{"computer_use_remote_access": false})
	if res.status != http.StatusOK {
		t.Fatalf("toggle: %d %s", res.status, res.body)
	}
	state := decodeState(t, res)
	if !state.Process || state.ComputerUseRemoteAccess || !state.ComputerUseRemoteAccessEffective {
		t.Fatalf("live state: %+v", state)
	}
	if got := h.runner.ComputerUseAccessRefusal(st.ID); got == "" {
		t.Fatal("live gate admitted after remote OFF")
	}
	h.runner.Close()
	h.holders.restart()
	h.runner = NewRunner(h.opts)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	h.runner.Start(func(string, string) {})
	h.runner.BindExecJobs(h.execJobs)
	t.Cleanup(h.runner.Close)
	h.quiesce(st.ID)
	hello, _, ok = h.runner.ResolveMCPToken(rec.MCPToken)
	state = h.state(st.ID)
	if !ok || !hello.ComputerUseRemoteAccess || !state.ComputerUseRemoteAccessEffective || state.ComputerUseRemoteAccess {
		t.Fatalf("rejoin snapshot hello=%+v state=%+v ok=%v", hello, state, ok)
	}
	res = h.route(localBrowser, http.MethodPost, "/agents/"+st.ID+"/stop", map[string]any{})
	if res.status != http.StatusOK {
		t.Fatalf("stop: %d %s", res.status, res.body)
	}
	if got := h.state(st.ID); got.ComputerUseRemoteAccess || got.ComputerUseRemoteAccessEffective {
		t.Fatalf("stopped snapshot: %+v", got)
	}
}

func TestComputerUseRemoteSQLiteNoopClosedCacheAndReopen(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	computerUseLocalOverride(t, h)
	setComputerUseRemoteProfiles(t, h.opts.Config, computerUseRemoteFixture())
	store, snap := openCutoverTestMeta(t, h.dir)
	r := NewRunner(h.opts)
	r.SetMeta(store, snap)
	r.Start(nil)
	t.Cleanup(r.Close)
	st, err := r.CreateLead(BackendClaude, h.root, LeadOptions{ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"})
	if err != nil {
		t.Fatal(err)
	}
	c := r.conv(st.ID)
	writes := 0
	c.do(func() { c.onPersistRecord = func(Record) error { writes++; return nil } })
	for range 2 {
		if _, err := r.SetComputerUseRemoteAccess(st.ID, true, "desk"); err != nil {
			t.Fatal(err)
		}
	}
	c.do(func() {
		if writes != 0 {
			t.Errorf("unchanged remote toggle attempted %d record writes", writes)
		}
		c.onPersistRecord = nil
	})
	if _, err := r.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	delete(r.closed, st.ID)
	delete(r.closedRows, st.ID)
	r.mu.Unlock()
	cached, ok := r.memoryRecordOf(st.ID)
	if !ok || !cached.ComputerUseRemoteAccess || cached.ComputerUseRemoteProfile != "desk" {
		t.Fatalf("cold summary lost remote binding: %+v", cached)
	}
	if refusal := r.ComputerUseAccessRefusal(st.ID); !strings.Contains(refusal, "open top-level") {
		t.Fatalf("closed gate: %s", refusal)
	}
	if computerUseLocalPrepared(r) {
		t.Fatal("remote-only lead prepared local gotto-hando")
	}
	r.Close()
	snap, err = store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r2 := NewRunner(h.opts)
	r2.SetMeta(store, snap)
	r2.Start(nil)
	t.Cleanup(r2.Close)
	restored, err := r2.Get(st.ID)
	if err != nil || !restored.ComputerUseRemoteAccess || restored.ComputerUseRemoteProfile != "desk" || !restored.ComputerUseRemoteAccessEffective {
		t.Fatalf("SQLite reload: %+v %v", restored, err)
	}
	reopened, err := r2.Reopen(st.ID)
	if err != nil || !reopened.ComputerUseRemoteAccess {
		t.Fatalf("reopen: %+v %v", reopened, err)
	}
	if refusal := r2.ComputerUseAccessRefusal(st.ID); refusal != "" {
		t.Fatalf("reopened live gate: %s", refusal)
	}
}

func TestComputerUseRemoteLaunchBindingBranches(t *testing.T) {
	t.Parallel()
	rec := Record{Lead: true, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk", MCPToken: "token", MCPHolder: "holder", HolderID: "holder"}
	for _, tc := range []struct {
		name                  string
		rec                   Record
		attach, durable, want bool
	}{
		{"fresh", rec, false, false, true},
		{"held rejoin", rec, true, false, false},
		{"durable rejoin", rec, true, true, true},
		{"bit without profile", Record{Lead: true, ComputerUseRemoteAccess: true}, false, false, false},
		{"held snapshot", Record{Lead: true, MCPComputerUseRemoteAccess: true, MCPToken: "t", MCPHolder: "h", HolderID: "h"}, true, false, true},
		{"wrong holder", Record{Lead: true, MCPComputerUseRemoteAccess: true, MCPToken: "t", MCPHolder: "old", HolderID: "new"}, true, false, false},
		{"parented lead", Record{Lead: true, Parent: &ParentRef{ReplyID: "p"}, ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"}, false, false, false},
		{"worker", Record{ComputerUseRemoteAccess: true, ComputerUseRemoteProfile: "desk"}, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := leadComputerUseRemoteAccess(tc.rec, tc.attach, tc.durable); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestComputerUseRemoteAmbientThreeLines(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		local, remote bool
		want          []string
	}{
		{"local only", true, false, []string{"local desktop only", `target: "local"`}},
		{"remote only", false, true, []string{"remote desktop only", `profile "desk"`, `target: "remote"`}},
		{"both", true, true, []string{"every call must pass target", `target: "local", args: ["--help"]`, `target: "remote", args: ["--help"]`}},
	} {
		for _, listed := range []bool{false, true} {
			c := &conv{rec: Record{Lead: true, ComputerUseAccess: tc.local}, ambient: ambientBlock("Base ambient.")}
			if tc.remote {
				c.rec.ComputerUseRemoteAccess, c.rec.ComputerUseRemoteProfile = true, "desk"
			}
			c.computerUseAccessEffective = listed && tc.local
			c.computerUseRemoteAccessEffective = listed && tc.remote
			hint := c.computerUseAmbient()
			if len(strings.Split(hint, "\n")) != 3 || !strings.Contains(hint, "one-line") {
				t.Fatalf("%s listed=%v: %q", tc.name, listed, hint)
			}
			for _, sub := range tc.want {
				if !strings.Contains(hint, sub) {
					t.Fatalf("%s listed=%v lacks %q: %q", tc.name, listed, sub, hint)
				}
			}
			if listed != !strings.Contains(hint, "ws/do") {
				t.Fatalf("%s listed=%v form: %q", tc.name, listed, hint)
			}
			if got := c.appendAmbient("turn", false); !strings.Contains(got, hint) {
				t.Fatalf("ambient composition: %s", got)
			}
		}
	}
	c := &conv{rec: Record{Lead: true, ComputerUseRemoteAccess: true}}
	if c.computerUseAmbient() != "" {
		t.Fatal("unbound remote bit produced a hint")
	}
}
