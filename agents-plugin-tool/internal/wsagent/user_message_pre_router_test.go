package wsagent

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestUserMessagePreRouterPersistenceProjectionAndReload(t *testing.T) {
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()

	wbFalse := false
	st, err := h.runner.CreateLead(BackendClaude, h.root, LeadOptions{
		WhiteboardFirst:      &wbFalse,
		UserMessagePreRouter: true,
	})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	if !st.UserMessagePreRouter || st.WhiteboardOnly || st.UserMessagePreRouterRev <= 0 {
		t.Fatalf("initial State = %+v, want pre-router true, whiteboard false, rev > 0", st)
	}
	meta, ok := h.runner.SessionMeta(st.ID)
	if !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != st.UserMessagePreRouterRev || meta.WhiteboardOnly || meta.WhiteboardOnlyRev <= 0 {
		t.Fatalf("initial SessionMeta = %+v (ok=%v), want independent true pre-router rev %d", meta, ok, st.UserMessagePreRouterRev)
	}
	snap, ok := h.runner.AgentRecord(st.ID)
	if !ok || !snap.UserMessagePreRouter || snap.WhiteboardOnly {
		t.Fatalf("initial AgentRecord = %+v (ok=%v), want pre-router true whiteboard false", snap, ok)
	}
	rec := h.record(st.ID)
	if !rec.UserMessagePreRouter || rec.WhiteboardOnly {
		t.Fatalf("initial Record = %+v, want pre-router true whiteboard false", rec)
	}
	raw, err := os.ReadFile(filepath.Join(wsdashboard.SessionDir(h.dir, st.ID), wsdashboard.AgentRecordFileName))
	if err != nil {
		t.Fatal(err)
	}
	var diskRec Record
	if err := json.Unmarshal(raw, &diskRec); err != nil || !diskRec.UserMessagePreRouter {
		t.Fatalf("record JSON missing persisted pre-router (err=%v): %s", err, raw)
	}

	h.restart()
	wstestutil.Wait(t, "restored pre-router lead", func() (bool, string) {
		return h.runner.resident(st.ID) != nil, "waiting for resident lead"
	})
	rec = h.record(st.ID)
	if !rec.UserMessagePreRouter || rec.WhiteboardOnly {
		t.Fatalf("reloaded Record = %+v, want pre-router true whiteboard false", rec)
	}
	reloaded := h.state(st.ID)
	if !reloaded.UserMessagePreRouter || reloaded.WhiteboardOnly || reloaded.UserMessagePreRouterRev <= 0 {
		t.Fatalf("reloaded State = %+v, want pre-router true rev > 0", reloaded)
	}
	meta, ok = h.runner.SessionMeta(st.ID)
	if !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != reloaded.UserMessagePreRouterRev || meta.WhiteboardOnly {
		t.Fatalf("reloaded SessionMeta = %+v (ok=%v), want pre-router true rev %d", meta, ok, reloaded.UserMessagePreRouterRev)
	}
	snap, ok = h.runner.AgentRecord(st.ID)
	if !ok || !snap.UserMessagePreRouter || snap.WhiteboardOnly {
		t.Fatalf("reloaded AgentRecord = %+v (ok=%v), want pre-router true whiteboard false", snap, ok)
	}

	legacyRaw := []byte(`{"reply_id":"lead-legacy","ws_session_key":"ws-legacy","root":"` + filepath.ToSlash(h.root) + `","profile":"lead","backend":"claude","lead":true}`)
	legacyRec, err := decodeRecord("agent.json", "lead-legacy", legacyRaw)
	if err != nil {
		t.Fatalf("decodeRecord(legacy): %v", err)
	}
	if legacyRec.UserMessagePreRouter {
		t.Fatal("legacy agent.json omitting user_message_pre_router decoded true")
	}
}

func TestUserMessagePreRouterStateJSONCompatibility(t *testing.T) {
	state := State{Lead: true, WhiteboardOnly: true, WhiteboardOnlyRev: 7, UserMessagePreRouter: true, UserMessagePreRouterRev: 42}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"user_message_pre_router":true`, `"user_message_pre_router_rev":42`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("state JSON lacks %s: %s", field, raw)
		}
	}
	var old struct {
		Lead              bool  `json:"lead,omitempty"`
		WhiteboardOnly    bool  `json:"whiteboard_only,omitempty"`
		WhiteboardOnlyRev int64 `json:"whiteboard_only_rev,omitempty"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatalf("old client rejected new state: %v", err)
	}
	if !old.Lead || !old.WhiteboardOnly || old.WhiteboardOnlyRev != 7 {
		t.Fatalf("old client state = %+v", old)
	}

	legacyRaw := []byte(`{"lead":true,"whiteboard_only":true,"user_message_pre_router":true}`)
	var got State
	if err := json.Unmarshal(legacyRaw, &got); err != nil {
		t.Fatalf("new client rejected old state: %v", err)
	}
	if !got.Lead || !got.WhiteboardOnly || !got.UserMessagePreRouter || got.UserMessagePreRouterRev != 0 {
		t.Fatalf("old state decoded to %+v", got)
	}
	encoded, err := json.Marshal(State{Lead: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"user_message_pre_router", "user_message_pre_router_rev"} {
		if strings.Contains(string(encoded), `"`+field+`"`) {
			t.Fatalf("zero additive field %s was not omitted: %s", field, encoded)
		}
	}
}

func TestSetUserMessagePreRouterStateAndGuards(t *testing.T) {
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	r := h.runner
	root := h.root
	errStatus := func(err error) int {
		var se interface{ HTTPStatus() int }
		if errors.As(err, &se) {
			return se.HTTPStatus()
		}
		return 0
	}

	lead, err := r.CreateLead(BackendClaude, root, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	initMeta, ok := r.SessionMeta(lead.ID)
	if !ok || initMeta.UserMessagePreRouter || initMeta.UserMessagePreRouterRev <= 0 || !initMeta.WhiteboardOnly || initMeta.WhiteboardOnlyRev <= 0 {
		t.Fatalf("initial SessionMeta = %+v (ok=%v)", initMeta, ok)
	}
	beforeNotify := h.notes.Load()

	// Idempotent toggle OFF returns the current revision without extra notify.
	sameRev, err := r.SetUserMessagePreRouter(lead.ID, false)
	if err != nil || sameRev != initMeta.UserMessagePreRouterRev {
		t.Fatalf("idempotent SetUserMessagePreRouter(false) = (%d, %v), want rev %d", sameRev, err, initMeta.UserMessagePreRouterRev)
	}
	if h.notes.Load() != beforeNotify {
		t.Fatalf("idempotent SetUserMessagePreRouter fired notify (%d -> %d)", beforeNotify, h.notes.Load())
	}

	onRev, err := r.SetUserMessagePreRouter(lead.ID, true)
	if err != nil || onRev <= initMeta.UserMessagePreRouterRev {
		t.Fatalf("SetUserMessagePreRouter(true) = (%d, %v), want > %d", onRev, err, initMeta.UserMessagePreRouterRev)
	}
	if h.notes.Load() <= beforeNotify {
		t.Fatal("expected notify callback on pre-router change")
	}
	meta, ok := r.SessionMeta(lead.ID)
	if !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != onRev || !meta.WhiteboardOnly || meta.WhiteboardOnlyRev != initMeta.WhiteboardOnlyRev {
		t.Fatalf("after ON SessionMeta = %+v (ok=%v), want pre-router true rev %d and whiteboard rev %d", meta, ok, onRev, initMeta.WhiteboardOnlyRev)
	}
	if st := h.state(lead.ID); !st.UserMessagePreRouter || st.UserMessagePreRouterRev != onRev || !st.WhiteboardOnly || st.WhiteboardOnlyRev != initMeta.WhiteboardOnlyRev {
		t.Fatalf("after ON State = %+v, want pre-router true rev %d and whiteboard rev %d", st, onRev, initMeta.WhiteboardOnlyRev)
	}
	if snap, ok := r.AgentRecord(lead.ID); !ok || !snap.UserMessagePreRouter {
		t.Fatalf("after ON AgentRecord = %+v (ok=%v)", snap, ok)
	}
	if rec, err := h.readRecord(lead.ID); err != nil || !rec.UserMessagePreRouter {
		t.Fatalf("after ON disk Record = %+v (err=%v)", rec, err)
	}

	// Idempotent ON also returns the current revision without extra notify.
	notifyAfterOn := h.notes.Load()
	sameRev, err = r.SetUserMessagePreRouter(lead.ID, true)
	if err != nil || sameRev != onRev || h.notes.Load() != notifyAfterOn {
		t.Fatalf("idempotent SetUserMessagePreRouter(true) = (%d, %v), notes %d -> %d", sameRev, err, notifyAfterOn, h.notes.Load())
	}

	offRev, err := r.SetUserMessagePreRouter(lead.ID, false)
	if err != nil || offRev <= onRev {
		t.Fatalf("SetUserMessagePreRouter(false) = (%d, %v), want > %d", offRev, err, onRev)
	}
	if meta, ok := r.SessionMeta(lead.ID); !ok || meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != offRev {
		t.Fatalf("after OFF SessionMeta = %+v (ok=%v), want false rev %d", meta, ok, offRev)
	}
	if rec, err := h.readRecord(lead.ID); err != nil || rec.UserMessagePreRouter {
		t.Fatalf("after OFF disk Record = %+v (err=%v), want false", rec, err)
	}

	// Companion create with the mode is refused, and toggling a companion is 403.
	if _, err := r.CreateLead(BackendClaude, root, LeadOptions{CompanionRole: "director", UserMessagePreRouter: true}); errStatus(err) != http.StatusBadRequest {
		t.Fatalf("companion create with pre-router = %d (err=%v), want 400", errStatus(err), err)
	}
	comp, err := r.CreateLead(BackendClaude, root, LeadOptions{CompanionRole: "director"})
	if err != nil {
		t.Fatalf("CreateLead(companion): %v", err)
	}
	if _, err := r.SetUserMessagePreRouter(comp.ID, true); errStatus(err) != http.StatusForbidden {
		t.Fatalf("companion toggle = %d (err=%v), want 403", errStatus(err), err)
	}

	// Spawned child -> 403.
	child, err := r.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               root,
		Prompt:             "child",
		Tier:               "small",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := r.SetUserMessagePreRouter(child.ID, true); errStatus(err) != http.StatusForbidden {
		t.Fatalf("child toggle = %d (err=%v), want 403", errStatus(err), err)
	}

	// Unknown -> 404.
	if _, err := r.SetUserMessagePreRouter("missing-id", true); errStatus(err) != http.StatusNotFound {
		t.Fatalf("unknown toggle = %d (err=%v), want 404", errStatus(err), err)
	}

	// Closed lead -> 409.
	if _, err := r.SetUserMessagePreRouter(lead.ID, true); err != nil {
		t.Fatalf("re-enable before close: %v", err)
	}
	if _, err := r.CloseConversation(lead.ID); err != nil {
		t.Fatalf("CloseConversation: %v", err)
	}
	if _, err := r.SetUserMessagePreRouter(lead.ID, false); errStatus(err) != http.StatusConflict {
		t.Fatalf("closed lead toggle = %d (err=%v), want 409", errStatus(err), err)
	}
}

func TestSetUserMessagePreRouterRevisionIndependenceAndPersistFailure(t *testing.T) {
	h := permissionHarness(t)
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	r := h.runner
	lead, err := r.CreateLead(BackendClaude, h.root, LeadOptions{})
	if err != nil {
		t.Fatalf("CreateLead: %v", err)
	}
	initMeta, ok := r.SessionMeta(lead.ID)
	if !ok || initMeta.UserMessagePreRouter || initMeta.UserMessagePreRouterRev <= 0 || !initMeta.WhiteboardOnly || initMeta.WhiteboardOnlyRev <= 0 {
		t.Fatalf("initial SessionMeta = %+v (ok=%v)", initMeta, ok)
	}

	wbRev, err := r.SetWhiteboardOnlyState(lead.ID, false)
	if err != nil || wbRev <= initMeta.WhiteboardOnlyRev {
		t.Fatalf("SetWhiteboardOnlyState(false) = (%d, %v), want > %d", wbRev, err, initMeta.WhiteboardOnlyRev)
	}
	meta, ok := r.SessionMeta(lead.ID)
	if !ok || meta.WhiteboardOnly || meta.WhiteboardOnlyRev != wbRev || meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != initMeta.UserMessagePreRouterRev {
		t.Fatalf("whiteboard toggle changed pre-router state or revision: %+v (ok=%v)", meta, ok)
	}

	preRev, err := r.SetUserMessagePreRouter(lead.ID, true)
	if err != nil || preRev <= initMeta.UserMessagePreRouterRev {
		t.Fatalf("SetUserMessagePreRouter(true) = (%d, %v), want > %d", preRev, err, initMeta.UserMessagePreRouterRev)
	}
	meta, ok = r.SessionMeta(lead.ID)
	if !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != preRev || meta.WhiteboardOnly || meta.WhiteboardOnlyRev != wbRev {
		t.Fatalf("pre-router toggle changed whiteboard state or revision: %+v (ok=%v)", meta, ok)
	}

	c, err := r.open(lead.ID)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var failPersist atomic.Bool
	failPersist.Store(true)
	if !c.do(func() {
		c.onPersistRecord = func(Record) error {
			if failPersist.Load() {
				return errors.New("injected persist error")
			}
			return nil
		}
	}) {
		t.Fatal("failed to install onPersistRecord hook")
	}
	beforeNotify := h.notes.Load()
	if _, err := r.SetUserMessagePreRouter(lead.ID, false); err == nil {
		t.Fatal("expected SetUserMessagePreRouter(false) to fail when persistence errors")
	}
	if h.notes.Load() != beforeNotify {
		t.Fatalf("failed toggle must not fire notify (%d -> %d)", beforeNotify, h.notes.Load())
	}
	meta, ok = r.SessionMeta(lead.ID)
	if !ok || !meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != preRev || meta.WhiteboardOnlyRev != wbRev {
		t.Fatalf("after failed toggle SessionMeta = %+v (ok=%v), want true rev %d whiteboard rev %d", meta, ok, preRev, wbRev)
	}
	if st := h.state(lead.ID); !st.UserMessagePreRouter || st.UserMessagePreRouterRev != preRev {
		t.Fatalf("after failed toggle State = %+v, want true rev %d", st, preRev)
	}
	if snap, ok := r.AgentRecord(lead.ID); !ok || !snap.UserMessagePreRouter {
		t.Fatalf("after failed toggle AgentRecord = %+v (ok=%v)", snap, ok)
	}
	if rec, err := h.readRecord(lead.ID); err != nil || !rec.UserMessagePreRouter {
		t.Fatalf("after failed toggle disk Record = %+v (err=%v), want true", rec, err)
	}

	failPersist.Store(false)
	retryRev, err := r.SetUserMessagePreRouter(lead.ID, false)
	if err != nil || retryRev <= preRev {
		t.Fatalf("retry SetUserMessagePreRouter(false) = (%d, %v), want > %d", retryRev, err, preRev)
	}
	meta, ok = r.SessionMeta(lead.ID)
	if !ok || meta.UserMessagePreRouter || meta.UserMessagePreRouterRev != retryRev || meta.WhiteboardOnlyRev != wbRev {
		t.Fatalf("after retry SessionMeta = %+v (ok=%v), want false rev %d whiteboard rev %d", meta, ok, retryRev, wbRev)
	}
	if rec, err := h.readRecord(lead.ID); err != nil || rec.UserMessagePreRouter {
		t.Fatalf("after retry disk Record = %+v (err=%v), want false", rec, err)
	}
}
