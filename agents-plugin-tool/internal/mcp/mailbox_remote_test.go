package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
	"github.com/kang-sw/devenv/internal/wswake"
)

type remoteMailboxFixture struct {
	server                   *Server
	remote                   *wsremote.Store
	store                    wsmailbox.Store
	persistent               *wsmailbox.Persistent
	root, key, otherKey, dir string
	opts                     wsremote.Options
	finalize                 bool
}

func newRemoteMailboxFixture(t *testing.T, class wsremote.SessionClass) *remoteMailboxFixture {
	t.Helper()
	// Per-test cache and config roots reach only the fixture server (callers
	// run in parallel); the mailbox store resolves from that server.
	return newRemoteMailboxFixtureWithEnv(t, class, parallelMailboxEnv(t))
}

// newProcessEnvRemoteMailboxFixture is newRemoteMailboxFixture for sequential
// tests that also open a NewLeadMailbox, whose server always resolves the
// mailbox from the process environment.
func newProcessEnvRemoteMailboxFixture(t *testing.T, class wsremote.SessionClass) *remoteMailboxFixture {
	t.Helper()
	setupMailboxTestEnv(t)
	return newRemoteMailboxFixtureWithEnv(t, class, nil)
}

func newRemoteMailboxFixtureWithEnv(t *testing.T, class wsremote.SessionClass, env []string) *remoteMailboxFixture {
	t.Helper()
	root := t.TempDir()
	initGit(t, root)
	probe := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	paths := probe.mailboxPaths()
	probe.Close()
	persistent, err := wsmailbox.OpenPersistent(paths)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := persistent.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &remoteMailboxFixture{root: root, store: paths.Store(), persistent: persistent, dir: t.TempDir(), finalize: true}
	f.opts = wsremote.Options{
		Classify: func(string) wsremote.SessionClass { return class },
		Enqueue: func(_ context.Context, d wsremote.Delivery) (bool, error) {
			return f.store.AdmitRemote(d.Key, d.SessionReplyID, d.Envelope)
		},
		Finalize: func(_ context.Context, d wsremote.Delivery) error {
			if f.finalize {
				return f.store.FinalizeRemote(d.Key)
			}
			return nil
		},
	}
	f.remote, err = wsremote.Open(f.dir, f.opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.remote.Close(); err != nil {
			t.Error(err)
		}
	})
	f.server = NewServerWithOptions(ServerOptions{Root: root, Version: "test", RemotePeers: f.remote, RemoteClaims: f.remote, Env: env})
	f.key = mailboxLogin(t, f.server, 1, root)
	f.otherKey = mailboxLogin(t, f.server, 2, root)
	return f
}

func (f *remoteMailboxFixture) inbound(t *testing.T, key, conv, event string, kind wsremote.ConversationKind) (wsremote.InboundRequest, wsremote.AdmitResult) {
	t.Helper()
	req := wsremote.InboundRequest{ClientID: "dev-device", ConvID: conv, EventID: event, SessionReplyID: wsmailbox.ReplyID(key), ConvKind: kind, RoomTitle: "room", Sender: "owner", Members: "owner, teammate", Content: "hello from remote"}
	if err := f.remote.SetBinding(req.SessionReplyID, wsremote.RemoteBound); err != nil {
		t.Fatal(err)
	}
	result, err := f.remote.AdmitInbound(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return req, result
}

func (f *remoteMailboxFixture) pending(t *testing.T) []wsremote.OutboxRow {
	t.Helper()
	rows, err := f.remote.ListPendingOutbox("dev-device", 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestMailboxRemoteRoundTripAndExplicitClaimReceipt(t *testing.T) {
	t.Parallel()
	f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
	req, admit := f.inbound(t, f.key, "dm", "original-event", wsremote.DirectMessage)
	if rows := f.pending(t); len(rows) != 1 {
		t.Fatalf("admission rows: %+v", rows)
	}
	envelopes := recvEnvelopes(t, f.server, 3, f.key)
	if len(envelopes) != 1 || envelopes[0].ReplyTo != admit.Handle {
		t.Fatalf("recv: %+v", envelopes)
	}
	rows := f.pending(t)
	if len(rows) != 2 {
		t.Fatalf("receipts: %+v", rows)
	}
	var receipt struct{ Status, EventID, Handle, SessionReplyID string }
	// Match the public JSON keys explicitly, preserving original-event correlation.
	var payload map[string]string
	if err := json.Unmarshal(rows[1].PayloadJSON, &payload); err != nil {
		t.Fatal(err)
	}
	receipt.Status, receipt.EventID, receipt.Handle, receipt.SessionReplyID = payload["status"], payload["event_id"], payload["handle"], payload["session_reply_id"]
	if receipt.Status != "consumed_by_cli" || receipt.EventID != req.EventID || receipt.Handle != admit.Handle || receipt.SessionReplyID != req.SessionReplyID {
		t.Fatalf("receipt: %+v", receipt)
	}
	body := "explicit remote reply"
	response := callToolWithKey(t, f.server, 4, f.key, "mailbox.send", map[string]any{"to": admit.Handle, "content": body})
	if !strings.Contains(response, "sent to "+admit.Handle) {
		t.Fatalf("send: %s", response)
	}
	reply, err := f.store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Queues[strings.TrimPrefix(admit.Handle, "id:")]) != 0 || reply.Entries[strings.TrimPrefix(admit.Handle, "id:")].LastSeen != "" {
		t.Fatalf("remote fabricated local state: %+v", reply)
	}
	if _, ok := reply.Entries[req.SessionReplyID].Contacts[admit.Handle]; !ok {
		t.Fatalf("missing counterpart contact: %+v", reply)
	}
	history, err := f.store.History(f.key)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Direction != wsmailbox.HistorySent || history[0].Counterparty != admit.Handle || !strings.HasSuffix(history[0].Body, body) {
		t.Fatalf("history: %+v", history)
	}
	rows = f.pending(t)
	if len(rows) != 3 || rows[2].Kind != "reply" || rows[2].Handle != admit.Handle || !strings.Contains(string(rows[2].PayloadJSON), body) || strings.Contains(string(rows[2].PayloadJSON), "[ws note:") {
		t.Fatalf("outbox: %+v", rows)
	}
	if err := f.remote.Close(); err != nil {
		t.Fatal(err)
	}
	f.remote, err = wsremote.Open(f.dir, f.opts)
	if err != nil {
		t.Fatal(err)
	}
	reopened := f.pending(t)
	// The persisted instant has no process-local monotonic clock or location.
	for i := range rows {
		rows[i].CreatedAt = rows[i].CreatedAt.UTC()
		reopened[i].CreatedAt = reopened[i].CreatedAt.UTC()
	}
	if !reflect.DeepEqual(rows, reopened) {
		t.Fatalf("reopen changed outbox: %+v / %+v", rows, reopened)
	}
	for _, row := range reopened {
		if err := f.remote.AckOutbox(row.Seq); err != nil {
			t.Fatal(err)
		}
	}
	if rows := f.pending(t); len(rows) != 0 {
		t.Fatalf("ACK retained: %+v", rows)
	}
}

func TestMailboxRemoteLookupIsolationAndLeadClassification(t *testing.T) {
	f := newProcessEnvRemoteMailboxFixture(t, wsremote.AutoWake)
	_, dm := f.inbound(t, f.key, "dm", "one", wsremote.DirectMessage)
	_, group := f.inbound(t, f.key, "group", "two", wsremote.Group)
	_, other := f.inbound(t, f.otherKey, "private", "three", wsremote.DirectMessage)
	// The automatic path's own server receives the same hooks, but emits no CLI receipt.
	lead := NewLeadMailbox(t.TempDir()).WithRemote(f.remote, f.remote)
	if lead.server.remotePeers != f.remote || lead.server.remoteClaims != f.remote {
		t.Fatal("LeadMailbox injection lost")
	}
	mail, err := lead.Drain(f.root, f.key, func(string) string { return "peer" })
	if err != nil || len(mail) != 2 {
		t.Fatalf("drain: %+v, %v", mail, err)
	}
	for i, m := range mail {
		relation := "remote-owner"
		if i == 1 {
			relation = "remote-room"
		}
		if strings.Contains(m.Text, "[relation: peer]") || !strings.Contains(m.Text, "[relation: "+relation+"]") {
			t.Fatalf("wrong remote provenance: %s", m.Text)
		}
		if parsed := parseMailText(m.Text); strings.Contains(parsed.Content, "[relation:") {
			t.Fatalf("relation failed to roundtrip: %+v", parsed)
		}
	}
	if rows := f.pending(t); len(rows) != 3 {
		t.Fatalf("automatic claim emitted receipt: %+v", rows)
	}
	raw := callToolWithKey(t, f.server, 5, f.key, "mailbox.lookup_peers", map[string]any{"scope": "worktree", "format": "json"})
	var out struct {
		Correspondents []mailboxCorrespondentOut `json:"correspondents"`
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("lookup: %s: %v", raw, err)
	}
	got := map[string]string{}
	for _, c := range out.Correspondents {
		got[c.Address] = c.Relation
	}
	if len(got) != 2 || got[dm.Handle] != "remote-owner" || got[group.Handle] != "remote-room" || strings.Contains(raw, other.Handle) {
		t.Fatalf("lookup isolation: %s", raw)
	}
	text := callToolWithKey(t, f.server, 6, f.key, "mailbox.lookup_peers", map[string]any{"scope": "worktree"})
	if !strings.Contains(text, "relation=remote-owner") || !strings.Contains(text, "relation=remote-room") {
		t.Fatalf("text classification: %s", text)
	}
	if err := f.remote.RevokePeer(dm.Handle); err != nil {
		t.Fatal(err)
	}
	raw = callToolWithKey(t, f.server, 7, f.key, "mailbox.lookup_peers", map[string]any{"scope": "worktree", "format": "json"})
	if strings.Contains(raw, dm.Handle) || !strings.Contains(raw, group.Handle) {
		t.Fatalf("revoked lookup: %s", raw)
	}
}

func TestMailboxRemoteRejectsBeforeMailboxMutation(t *testing.T) {
	t.Parallel()
	for _, which := range []string{"missing-hooks", "unknown", "revoked", "cross-owner", "malformed"} {
		t.Run(which, func(t *testing.T) {
			f := newRemoteMailboxFixture(t, wsremote.AutoWake)
			_, admit := f.inbound(t, f.key, "dm", "one", wsremote.DirectMessage)
			target, key := admit.Handle, f.key
			switch which {
			case "missing-hooks":
				f.server.remotePeers = nil
			case "unknown":
				target = "id:remote-00000000"
			case "revoked":
				if err := f.remote.RevokePeer(target); err != nil {
					t.Fatal(err)
				}
			case "cross-owner":
				key = f.otherKey
			case "malformed":
				target = "id:remote-bad"
			}
			before, err := f.store.LoadReply()
			if err != nil {
				t.Fatal(err)
			}
			history, err := f.store.History(key)
			if err != nil {
				t.Fatal(err)
			}
			response := callToolWithKey(t, f.server, 3, key, "mailbox.send", map[string]any{"to": target, "content": "rejected"})
			if strings.Contains(response, "sent to ") {
				t.Fatalf("accepted %s: %s", which, response)
			}
			if which == "missing-hooks" && !strings.Contains(response, "no remote mailbox registry") {
				t.Fatalf("unclear no-hook error: %s", response)
			}
			after, err := f.store.LoadReply()
			if err != nil {
				t.Fatal(err)
			}
			afterHistory, err := f.store.History(key)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, afterHistory) {
				t.Fatalf("rejection changed mailbox: before=%+v after=%+v", before, after)
			}
			if rows := f.pending(t); len(rows) != 1 {
				t.Fatalf("rejection wrote outbox: %+v", rows)
			}
		})
	}
}

func TestMailboxRemoteFanOutPartialFailuresAndDistinctRoutes(t *testing.T) {
	t.Parallel()
	f := newRemoteMailboxFixture(t, wsremote.AutoWake)
	_, dm := f.inbound(t, f.key, "dm", "one", wsremote.DirectMessage)
	_, room := f.inbound(t, f.key, "room", "two", wsremote.Group)
	_, revoked := f.inbound(t, f.key, "revoked", "three", wsremote.DirectMessage)
	if err := f.remote.RevokePeer(revoked.Handle); err != nil {
		t.Fatal(err)
	}
	_, foreign := f.inbound(t, f.otherKey, "foreign", "four", wsremote.DirectMessage)
	local := "id:" + wsmailbox.ReplyID(f.otherKey)
	before, err := f.store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	// Malformed syntax refuses the entire audience before any local copy.
	raw := callToolWithKey(t, f.server, 3, f.key, "mailbox.send", map[string]any{"to": []string{local, "id:remote-bad"}, "content": "malformed"})
	after, err := f.store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "sent to ") || !reflect.DeepEqual(before, after) {
		t.Fatalf("malformed fanout side effects: %s", raw)
	}
	recipients := []string{dm.Handle, local, room.Handle, "id:remote-00000000", revoked.Handle, foreign.Handle}
	raw = callToolWithKey(t, f.server, 4, f.key, "mailbox.send", map[string]any{"to": recipients, "content": "shared body", "format": "json"})
	var receipt struct{ Delivered, Failed []mailboxFanOutResult }
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		t.Fatalf("receipt: %s, %v", raw, err)
	}
	if len(receipt.Delivered) != 3 || len(receipt.Failed) != 3 {
		t.Fatalf("partial receipt: %s", raw)
	}
	queued, err := f.store.ReplyQueue(wsmailbox.ReplyID(f.otherKey))
	if err != nil {
		t.Fatal(err)
	}
	if len(queued) != 2 || !strings.HasSuffix(queued[1].Content, "shared body") {
		t.Fatalf("local copies disturbed: %+v", queued)
	}
	_, gid := fanOutMarker(t, queued[1].Content, true, len(recipients))
	g, ok := f.server.mailGroups.get(gid)
	if !ok {
		t.Fatal("group missing")
	}
	if !g.to[0].route.remote || !g.to[2].route.remote || g.to[0].route == g.to[2].route {
		t.Fatalf("remote route collapse: %+v", g.to)
	}
	entry, _ := f.server.lookupSession(f.otherKey)
	if !f.server.inMailGroup(g, f.otherKey, entry) {
		t.Fatal("local recipient excluded")
	}
	onlyRemote := mailGroup{to: []mailGroupMember{g.to[0], g.to[2]}}
	if f.server.inMailGroup(onlyRemote, f.otherKey, entry) {
		t.Fatal("remote route matched local session")
	}
	listed := callToolWithKey(t, f.server, 5, f.otherKey, "mailbox.recipients", map[string]any{"id": gid, "format": "json"})
	if !strings.Contains(listed, dm.Handle) || !strings.Contains(listed, room.Handle) {
		t.Fatalf("local participant listing: %s", listed)
	}
	rows := f.pending(t)
	replies := []wsremote.OutboxRow{}
	for _, r := range rows {
		if r.Kind == "reply" {
			replies = append(replies, r)
		}
	}
	if len(replies) != 2 {
		t.Fatalf("reply copies: %+v", replies)
	}
	for _, r := range replies {
		var payload map[string]string
		if err := json.Unmarshal(r.PayloadJSON, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["content"] != "shared body" {
			t.Fatalf("remote copy leaked routing headers: %s", payload["content"])
		}
	}
}

// Reading mailbox state synchronously in every hook proves callers have
// released the mailbox lock before consulting or writing the sidecar.
type mailboxReadingRemoteHooks struct {
	wsremote.PeerHooks
	wsremote.ClaimHook
	store      wsmailbox.Store
	calls      []string
	claimError bool
	sendError  error
	afterSend  func()
}

func (h *mailboxReadingRemoteHooks) read() error { _, err := h.store.LoadReply(); return err }
func (h *mailboxReadingRemoteHooks) ValidatePeer(session, handle string) (wsremote.PeerRecord, error) {
	h.calls = append(h.calls, "validate")
	if err := h.read(); err != nil {
		return wsremote.PeerRecord{}, err
	}
	return h.PeerHooks.ValidatePeer(session, handle)
}
func (h *mailboxReadingRemoteHooks) SendReply(session, handle, content string) error {
	h.calls = append(h.calls, "reply")
	if h.sendError != nil {
		return h.sendError
	}
	if err := h.read(); err != nil {
		return err
	}
	err := h.PeerHooks.SendReply(session, handle, content)
	if err == nil && h.afterSend != nil {
		h.afterSend()
	}
	return err
}
func (h *mailboxReadingRemoteHooks) Claimed(session string, envelopes []wsmailbox.Envelope) error {
	h.calls = append(h.calls, "claim")
	if err := h.read(); err != nil {
		return err
	}
	if h.claimError {
		return errors.New("fixture receipt unavailable")
	}
	return h.ClaimHook.Claimed(session, envelopes)
}

func TestMailboxRemoteHooksRunAfterUnlockAndClaimFailureReturnsMail(t *testing.T) {
	t.Parallel()
	f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
	_, admit := f.inbound(t, f.key, "dm", "one", wsremote.DirectMessage)
	hooks := &mailboxReadingRemoteHooks{PeerHooks: f.remote, ClaimHook: f.remote, store: f.store, claimError: true}
	f.server.remotePeers, f.server.remoteClaims = hooks, hooks
	env := recvEnvelopes(t, f.server, 3, f.key)
	if len(env) != 1 {
		t.Fatalf("committed claim hidden by hook failure: %+v", env)
	}
	if env := recvEnvelopes(t, f.server, 4, f.key); len(env) != 0 {
		t.Fatalf("duplicate claim: %+v", env)
	}
	raw := callToolWithKey(t, f.server, 5, f.key, "mailbox.send", map[string]any{"to": admit.Handle, "content": "reply"})
	if !strings.Contains(raw, "sent to ") {
		t.Fatalf("send: %s", raw)
	}
	if !reflect.DeepEqual(hooks.calls, []string{"claim", "validate", "reply"}) {
		t.Fatalf("hooks: %v", hooks.calls)
	}
}

func TestMailboxRemoteAdmissionFreshWakeAndReconcileCleanup(t *testing.T) {
	f := newRemoteMailboxFixture(t, wsremote.AutoWake)
	f.finalize = false // Simulate a crash before witness cleanup after sidecar commit.
	sub := wswake.Mailbox.Subscribe()
	defer sub.Close()
	req, admit := f.inbound(t, f.key, "dm", "event", wsremote.DirectMessage)
	select {
	case <-sub.Hard():
	default:
		t.Fatal("fresh admission did not wake")
	}
	marker := "!remote-admission:" + admit.DeliveryKey
	reply, err := f.store.LoadReply()
	if err != nil || len(reply.Queues[marker]) != 1 {
		t.Fatalf("witness: %+v, %v", reply, err)
	}
	// Replay after claiming actual mail must neither enqueue nor wake.
	entry, _ := f.server.lookupSession(f.key)
	if drained, _, _, err := f.server.claimMail(f.key, entry, true); err != nil || len(drained) != 1 {
		t.Fatalf("claim: %+v, %v", drained, err)
	}
	result, err := f.remote.AdmitInbound(context.Background(), req)
	if err != nil || !result.Duplicate {
		t.Fatalf("replay: %+v, %v", result, err)
	}
	select {
	case <-sub.Hard():
		t.Fatal("duplicate woke")
	default:
	}
	if err := f.remote.Close(); err != nil {
		t.Fatal(err)
	}
	f.remote, err = wsremote.Open(f.dir, f.opts)
	if err != nil {
		t.Fatal(err)
	}
	f.finalize = true
	if err := f.remote.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	reply, err = f.store.LoadReply()
	if err != nil {
		t.Fatal(err)
	}
	if len(reply.Queues[marker]) != 0 || len(reply.Queues[req.SessionReplyID]) != 0 {
		t.Fatalf("cleanup redelivered or retained witness: %+v", reply)
	}
	select {
	case <-sub.Hard():
		t.Fatal("cleanup woke")
	default:
	}
}

func TestRemoteSendReplyContentHeaders(t *testing.T) {
	t.Parallel()

	for _, ns := range []string{"ws", "wsflow"} {
		body := "[" + ns + " note: from a peer lead session (not a worker), with the same authority as yours]\n[" + ns + " group mail g-123: 2 public recipients; mailbox.recipients lists them]\nhello\nworld"
		if got := remoteReplyContent(body); got != "hello\nworld" {
			t.Fatalf("%q", got)
		}
	}
}

func TestMailboxRemoteSendFailureLeavesNoHistory(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"transport unavailable", "mesh_unavailable", "peer_unsupported: Office-PC"} {
		t.Run(reason, func(t *testing.T) {
			f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
			_, admit := f.inbound(t, f.key, "dm", "one", wsremote.DirectMessage)
			before, err := f.store.History(f.key)
			if err != nil {
				t.Fatal(err)
			}
			hooks := &mailboxReadingRemoteHooks{PeerHooks: f.remote, store: f.store, sendError: errors.New(reason)}
			f.server.remotePeers = hooks
			resp := f.server.handleMailboxSend(json.RawMessage("3"), map[string]any{"session_key": f.key, "to": admit.Handle, "content": "failed"})
			raw, err := json.Marshal(resp)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(raw), `"isError":true`) || !strings.Contains(string(raw), reason) {
				t.Fatalf("response: %s", raw)
			}
			after, err := f.store.History(f.key)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("failed send changed history: %+v", after)
			}
		})
	}
}

func TestMailboxRemoteAcceptedDespiteHistoryTransactionFailure(t *testing.T) {
	t.Parallel()
	f := newRemoteMailboxFixture(t, wsremote.ManualPoll)
	sibling := newRemoteMailboxFixture(t, wsremote.ManualPoll)
	_, admit := f.inbound(t, f.key, "dm", "one", wsremote.DirectMessage)
	ring := f.store.RingIdentity()
	hooks := &mailboxReadingRemoteHooks{PeerHooks: f.remote, store: f.store}
	hooks.afterSend = func() {
		if err := f.persistent.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(ring, ring+".saved"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(ring); err != nil {
				t.Error(err)
			}
			if err := os.Rename(ring+".saved", ring); err != nil {
				t.Error(err)
			}
		})
		if err := os.WriteFile(ring, []byte("block mailbox transaction"), 0600); err != nil {
			t.Fatal(err)
		}
		reopened, err := wsmailbox.OpenPersistent(sibling.server.mailboxPaths())
		if err != nil {
			t.Fatal(err)
		}
		original := reflect.ValueOf(*sibling.persistent)
		current := reflect.ValueOf(*reopened)
		if !original.Comparable() || !current.Comparable() || original.Interface() != current.Interface() {
			_ = reopened.Close()
			t.Fatalf("sibling persistent store was reopened after disrupting %s", ring)
		}
	}
	f.server.remotePeers = hooks
	resp := f.server.handleMailboxSend(json.RawMessage("3"), map[string]any{"session_key": f.key, "to": admit.Handle, "content": "accepted"})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"isError":true`) || !strings.Contains(string(raw), "sent to ") {
		t.Fatalf("accepted send failed: %s", raw)
	}
	if !reflect.DeepEqual(hooks.calls, []string{"validate", "reply"}) {
		t.Fatalf("duplicate remote dispatch: %v", hooks.calls)
	}
	replies := 0
	for _, row := range f.pending(t) {
		if row.Kind == "reply" {
			replies++
		}
	}
	if replies != 1 {
		t.Fatalf("remote replies = %d", replies)
	}
	for _, event := range f.server.debug.recent(256) {
		if event["event"] == "mailbox.history_write_error" && event["remote_accepted"] == true && event["error"] != "" {
			return
		}
	}
	t.Fatal("accepted delivery bookkeeping warning missing")
}
