package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsremote"
)

// remoteMailbox is constructed before either producer. Its immutable facade
// keeps connections and LeadMailbox fail-closed until the under-lock open.
// Only startup/recovery reads files; eligibility and attribution read memory.
type remoteMailbox struct {
	store  atomic.Pointer[wsremote.Store]
	daemon atomic.Pointer[wsdashboard.Daemon]
	runner *wsagent.Runner
	log    io.Writer
	ready  atomic.Bool
	mu     sync.Mutex
	// Separate per-session enqueue gates never nest inside the binding/store
	// lock. Refcounts include waiters and retire idle gates immediately.
	enqueueMu sync.Mutex
	enqueues  map[string]*companionEnqueueGate
	// tails correlates exact daemon-authored mail, including body and timestamp.
	// It is seeded from sidecar recovery and before an unlocked enqueue can wake.
	tails map[string]map[string]string
}

func newRemoteMailbox(log io.Writer) *remoteMailbox {
	return &remoteMailbox{log: log, tails: map[string]map[string]string{}}
}

func (m *remoteMailbox) open(dir string, d *wsdashboard.Daemon, runner *wsagent.Runner) error {
	m.runner = runner
	m.daemon.Store(d)
	paths := wsmailbox.Paths{}
	if _, err := wsmailbox.OpenPersistent(paths); err != nil {
		return err
	}
	store, err := wsremote.Open(dir, wsremote.Options{
		Classify: m.classify,
		Enqueue: func(ctx context.Context, del wsremote.Delivery) (bool, error) {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			s := m.store.Load()
			d := m.daemon.Load()
			// A superseded prepared delivery never follows its binding alias.
			if s != nil && s.BindingTarget(del.SessionReplyID) != del.SessionReplyID {
				return false, &wsremote.Error{Code: wsremote.SessionStopped, Detail: "companion session is no longer current"}
			}
			companion := d != nil && del.SessionReplyID == d.CompanionBrainReplyID()
			if !companion && m.runner != nil {
				if meta, ok := m.runner.SessionMeta(del.SessionReplyID); ok {
					companion = meta.IsCompanion
				}
			}
			if companion {
				release := m.FenceCompanionEnqueue(del.SessionReplyID)
				defer release()
				if err := ctx.Err(); err != nil {
					return false, err
				}
				// Preparation released the store lock before this callback.
				// Recheck after the fence, before attribution or mailbox writes,
				// without hydrating cold records for unrelated session IDs.
				if s == nil || s.BindingTarget(del.SessionReplyID) != del.SessionReplyID ||
					d == nil || !d.CompanionRemoteEligible(del.SessionReplyID) {
					return false, &wsremote.Error{Code: wsremote.SessionStopped, Detail: "companion session is no longer current"}
				}
			}
			m.remember(del)
			return paths.Store().AdmitRemote(del.Key, del.SessionReplyID, del.Envelope)
		},
		Finalize: func(ctx context.Context, del wsremote.Delivery) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return paths.Store().FinalizeRemote(del.Key)
		},
		Logf: func(format string, args ...any) { fmt.Fprintf(m.log, format+"\n", args...) },
	})
	if err != nil {
		return err
	}
	for _, del := range store.Deliveries() {
		m.remember(del)
	}
	m.store.Store(store)
	d.SetCompanionRemoteBindings(store)
	return nil
}

// companionEnqueueGate serializes only deliveries to one companion ID. Other
// sessions retain their existing enqueue path.
type companionEnqueueGate struct {
	mu    sync.Mutex
	users int
}

// FenceCompanionEnqueue is Runner's optional final handoff fence. It must stay
// independent of remote binding locks and submission callbacks: Commit may
// hold it while source and target actors persist their durable input.
func (m *remoteMailbox) FenceCompanionEnqueue(id string) func() {
	m.enqueueMu.Lock()
	if m.enqueues == nil {
		m.enqueues = make(map[string]*companionEnqueueGate)
	}
	gate := m.enqueues[id]
	if gate == nil {
		gate = &companionEnqueueGate{}
		m.enqueues[id] = gate
	}
	gate.users++
	m.enqueueMu.Unlock()
	gate.mu.Lock()
	return func() {
		gate.mu.Unlock()
		m.enqueueMu.Lock()
		gate.users--
		if gate.users == 0 {
			delete(m.enqueues, id)
		}
		m.enqueueMu.Unlock()
	}
}

func (m *remoteMailbox) classify(id string) wsremote.SessionClass {
	if !m.ready.Load() {
		return wsremote.Ineligible
	}
	d := m.daemon.Load()
	if d == nil || d.Index() == nil || !d.Index().Loaded() {
		return wsremote.Ineligible
	}
	// Explicit indexed closure/stopped state wins even over a retained runner.
	session, indexed := d.Index().PeekSession(id)
	if indexed && !d.RemoteSessionAdmissionAllowed(session) {
		return wsremote.Ineligible
	}
	if d.RemoteSessionWakeable(id) {
		return wsremote.AutoWake
	}
	// Match remote_chat_routes.go / sessionCompacting: read RAM-only SessionMeta
	// for open, non-hidden hosted sessions so retire-first compaction keeps
	// inbound remote messages queued until the replacement holder starts.
	compacting := false
	if m.runner != nil && indexed && session.Hosted && session.EndedAt == "" && !session.Hidden &&
		session.Lifecycle != wsdashboard.SessionArchived && session.Lifecycle != wsdashboard.SessionPendingDeletion {
		if meta, ok := m.runner.SessionMeta(id); ok {
			compacting = meta.Compacting
		}
	}
	return classifyRemoteSession(session, indexed, compacting, func() (wsremote.SessionClass, bool) {
		if m.runner == nil {
			return "", false
		}
		return m.runner.RemoteSessionClass(id)
	})
}

// CompanionRemoteEligible supplies Runner's fail-closed Brain admission gate.
func (m *remoteMailbox) CompanionRemoteEligible(id string) bool {
	d := m.daemon.Load()
	return d != nil && d.CompanionRemoteEligible(id)
}

func classifyRemoteSession(session wsdashboard.Session, indexed, compacting bool, owner func() (wsremote.SessionClass, bool)) wsremote.SessionClass {
	if indexed {
		if session.Hidden || session.Lifecycle == wsdashboard.SessionArchived {
			return wsremote.Ineligible
		}
		if session.EndedAt != "" || session.Lifecycle == wsdashboard.SessionPendingDeletion {
			return wsremote.Stopped
		}
		if session.Lifecycle == wsdashboard.SessionStopped && !(compacting && session.Hosted) {
			return wsremote.Stopped
		}
	}
	if class, owned := owner(); owned {
		return class
	}
	if !indexed {
		return wsremote.Ineligible
	}
	if compacting && session.Hosted {
		return wsremote.AutoWake
	}
	if !session.Live {
		return wsremote.Stopped
	}
	if session.Hosted {
		return wsremote.Ineligible
	}
	return wsremote.ManualPoll
}

// reconcile runs after the daemon's startup registry load is complete. Prepared
// intents remain in the sidecar if eligibility is temporarily unavailable.
func (m *remoteMailbox) reconcile(ctx context.Context) error {
	m.ready.Store(true)
	s, err := m.available()
	if err != nil {
		return err
	}
	return s.Reconcile(ctx)
}
func (m *remoteMailbox) close() error {
	m.ready.Store(false)
	if s := m.store.Load(); s != nil {
		return s.Close()
	}
	return nil
}
func (m *remoteMailbox) available() (*wsremote.Store, error) {
	if m != nil {
		if s := m.store.Load(); s != nil {
			return s, nil
		}
	}
	return nil, &wsremote.Error{Code: wsremote.PeerUnavailable, Detail: "remote mailbox is unavailable"}
}
func (m *remoteMailbox) ValidatePeer(id, handle string) (wsremote.PeerRecord, error) {
	s, e := m.available()
	if e != nil {
		return wsremote.PeerRecord{}, e
	}
	return s.ValidatePeer(id, handle)
}
func (m *remoteMailbox) SendReply(id, handle, content string) error {
	s, e := m.available()
	if e != nil {
		return e
	}
	return s.SendReply(id, handle, content)
}
func (m *remoteMailbox) SystemNotice(id, handle, content string) error {
	s, e := m.available()
	if e != nil {
		return e
	}
	return s.SystemNotice(id, handle, content)
}
func (m *remoteMailbox) Claimed(id string, mail []wsmailbox.Envelope) error {
	s, e := m.available()
	if e != nil {
		return e
	}
	return s.Claimed(id, mail)
}

func (m *remoteMailbox) remember(del wsremote.Delivery) {
	rel := "remote-owner"
	if strings.HasPrefix(del.Envelope.Content, "[remote-mesh: ") {
		rel = "remote"
	}
	if strings.HasPrefix(del.Envelope.Content, "[ws note: group room ") {
		rel = "remote-room"
	}
	tail := fmt.Sprintf("mail from %s (%s):\n[relation: %s]\n%s", del.Handle, del.Envelope.SentAt, rel, del.Envelope.Content)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tails[del.SessionReplyID] == nil {
		m.tails[del.SessionReplyID] = map[string]string{}
	}
	m.tails[del.SessionReplyID][tail] = del.Handle
}
func (m *remoteMailbox) handles(id string, texts []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var handles []string
	for _, text := range texts {
		// Drop only the daemon's outer batch paragraph. Never search arbitrary
		// content for a handle or an embedded forged mail envelope.
		if strings.HasPrefix(text, "[ws mailbox] ") {
			_, text, _ = strings.Cut(text, "\n\n")
		}
		if h := m.tails[id][text]; h != "" {
			handles = append(handles, h)
		}
	}
	return handles
}
func (m *remoteMailbox) SubmittedMail(id string, texts []string) error {
	handles := m.handles(id, texts)
	if len(handles) == 0 {
		return nil
	}
	s, e := m.available()
	if e != nil {
		return e
	}
	return s.SubmittedHandles(id, handles)
}
func (m *remoteMailbox) StageMail(id, input string, texts []string) error {
	handles := m.handles(id, texts)
	if len(handles) == 0 {
		return nil
	}
	s, e := m.available()
	if e != nil {
		return e
	}
	return s.StageInput(id, input, handles)
}
func (m *remoteMailbox) SubmittedInput(id, input string) error {
	s, e := m.available()
	if e != nil {
		return nil
	}
	return s.SubmittedInput(id, input)
}
func (m *remoteMailbox) DiscardInput(id, input string) error {
	s, e := m.available()
	if e != nil {
		return nil
	}
	return s.DiscardInput(id, input)
}
func (m *remoteMailbox) EndTurn(id string) error {
	s, e := m.available()
	if e != nil {
		return nil
	}
	if e = s.EndTurn(id); e != nil {
		return e
	}
	return s.FinishInputs(id)
}

func remoteHandle(from string) (string, bool) {
	return wsmailbox.RemoteHandle(from)
}
func (m *remoteMailbox) notice(from, id, content string) bool {
	handle, remote := remoteHandle(from)
	if !remote {
		return false
	}
	if err := m.SystemNotice(id, handle, content); err != nil {
		fmt.Fprintf(m.log, "agent %s: remote refusal to %s: %v\n", id, handle, err)
	}
	return true
}
func (m *remoteMailbox) wakeRefused() func(string, string, string) {
	local := mcp.AgentWakeRefused(m.log)
	return func(from, id, reason string) {
		content := mcp.AgentWakeRefusedText(id, reason)
		if !m.notice(from, id, content) {
			local(from, id, reason)
		}
	}
}
func (m *remoteMailbox) undeliverable() func(string, string, string) {
	local := mcp.AgentWakeUndeliverable(m.log)
	return func(from, id, reason string) {
		content := mcp.AgentWakeUndeliverableText(id, reason)
		if !m.notice(from, id, content) {
			local(from, id, reason)
		}
	}
}
func (m *remoteMailbox) checkoutReleased() func(string, string, string, string) {
	local := mcp.AgentCheckoutReleased(m.log)
	return func(from, id, checkout, reason string) {
		content := mcp.AgentCheckoutReleasedText(id, checkout, reason)
		if !m.notice(from, id, content) {
			local(from, id, checkout, reason)
		}
	}
}

func (m *remoteMailbox) MeshPeers(owner string) []wsremote.MeshPeerView {
	if s := m.store.Load(); s != nil {
		return s.MeshPeers(owner)
	}
	return nil
}

func (m *remoteMailbox) PostMeshNotice(id, text string) error {
	return wsremote.PostMeshNotice(id, text, time.Now())
}
