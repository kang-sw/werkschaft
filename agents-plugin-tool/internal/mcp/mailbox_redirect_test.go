package mcp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var _ mailRedirectLookup = (*wsagent.Runner)(nil)

type fakeMailRedirectHost struct {
	AgentHost
	mu        sync.Mutex
	gen       uint64
	redirects map[string]string
	retired   map[string]bool
	drained   []string
	holds     map[string]*wsagent.CollectionMailHold
	holdCalls []string
}

func (h *fakeMailRedirectHost) LookupMailRedirect(id string) (string, <-chan struct{}, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.retired[id] && h.redirects[id] == "" {
		return "", nil, fmt.Errorf("retired mailbox")
	}
	return h.redirects[id], nil, nil
}

func (h *fakeMailRedirectHost) MailRouteGeneration() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gen
}

func (h *fakeMailRedirectHost) DrainDeadBindingMail(replyID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.drained = append(h.drained, replyID)
}

func (h *fakeMailRedirectHost) drainedIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.drained...)
}

type fakeMailRedirectCallerBinding struct {
	CallerBindingReader
	host *fakeMailRedirectHost
}

func (b fakeMailRedirectCallerBinding) LookupMailRedirect(id string) (string, <-chan struct{}, error) {
	return b.host.LookupMailRedirect(id)
}

func (b fakeMailRedirectCallerBinding) MailRouteGeneration() uint64 {
	return b.host.MailRouteGeneration()
}

func (b fakeMailRedirectCallerBinding) DrainDeadBindingMail(replyID string) {
	b.host.DrainDeadBindingMail(replyID)
}

func (b fakeMailRedirectCallerBinding) CollectionMail(_ string, recipient string) *wsagent.CollectionMailHold {
	b.host.mu.Lock()
	defer b.host.mu.Unlock()
	b.host.holdCalls = append(b.host.holdCalls, recipient)
	if b.host.holds == nil {
		return nil
	}
	return b.host.holds[recipient]
}

// plainAgentsHost implements AgentHost without a route lookup.
type plainAgentsHost struct {
	AgentHost
}

func newMailboxRedirectFixture(t *testing.T) (root string, s *Server, host *fakeMailRedirectHost) {
	t.Helper()
	setupMailboxTestEnv(t)
	root = t.TempDir()
	var err error
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	initGit(t, root)
	s = NewServer(root, "test")
	host = &fakeMailRedirectHost{
		redirects: map[string]string{},
		retired:   map[string]bool{},
		holds:     map[string]*wsagent.CollectionMailHold{},
	}
	s.agents = host
	s.callerBinding = fakeMailRedirectCallerBinding{host: host}
	return root, s, host
}

func TestMailboxRedirectSingleHopDeliverAndNudge(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)
	sourceKey := mailboxLogin(t, s, 2, root)
	targetKey := mailboxLogin(t, s, 3, root)

	senderID := wsmailbox.ReplyID(senderKey)
	sourceID := wsmailbox.ReplyID(sourceKey)
	targetID := wsmailbox.ReplyID(targetKey)
	host.redirects[sourceID] = targetID

	resp := callToolWithKey(t, s, 10, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "hello moved peer",
	})
	if !strings.Contains(resp, "sent to "+wsmailbox.ReplyIDPrefix+sourceID) {
		t.Fatalf("unexpected send response: %s", resp)
	}
	if !strings.Contains(resp, "redirected_to: "+wsmailbox.ReplyIDPrefix+targetID) {
		t.Fatalf("text response missing redirected_to line: %s", resp)
	}

	// Source queue stays empty; target queue receives the envelope.
	if q, err := s.mailboxPaths().Store().ReplyQueue(sourceID); err != nil || len(q) != 0 {
		t.Fatalf("source queue = %#v, err=%v; want empty", q, err)
	}
	targetEnvs := recvEnvelopes(t, s, 11, targetKey)
	if len(targetEnvs) != 1 || !strings.Contains(targetEnvs[0].Content, "hello moved peer") {
		t.Fatalf("target received %#v, want 1 redirected envelope", targetEnvs)
	}

	// DrainDeadBindingMail and CollectionMail both ran against targetID, not sourceID.
	drained := host.drainedIDs()
	if len(drained) != 1 || drained[0] != targetID {
		t.Fatalf("DrainDeadBindingMail called with %v, want [%s]", drained, targetID)
	}
	host.mu.Lock()
	holdCalls := append([]string(nil), host.holdCalls...)
	host.mu.Unlock()
	if len(holdCalls) != 1 || holdCalls[0] != targetID {
		t.Fatalf("CollectionMail called with %v, want [%s]", holdCalls, targetID)
	}

	// Sender received exactly one system redirect nudge.
	senderEnvs := recvEnvelopes(t, s, 12, senderKey)
	if len(senderEnvs) != 1 {
		t.Fatalf("sender received %d messages, want 1 nudge: %#v", len(senderEnvs), senderEnvs)
	}
	nudge := senderEnvs[0]
	if nudge.Label != wsmailbox.SystemLabel || nudge.From != "" || nudge.ReplyTo != "" {
		t.Fatalf("nudge envelope metadata = %#v, want Label=%q and empty From/ReplyTo", nudge, wsmailbox.SystemLabel)
	}
	if !strings.HasPrefix(nudge.Content, mailRedirectNudgePrefix) ||
		!strings.Contains(nudge.Content, wsmailbox.ReplyIDPrefix+sourceID) ||
		!strings.Contains(nudge.Content, wsmailbox.ReplyIDPrefix+targetID) {
		t.Fatalf("unexpected nudge content: %q", nudge.Content)
	}

	// Second send from the same sender to the same source still redirects,
	// returns redirected_to in JSON, and does NOT emit a second nudge.
	jsonResp := callToolWithKey(t, s, 13, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "second message",
		"format":  "json",
	})
	var parsed map[string]any
	if err := json.Unmarshal([]byte(jsonResp), &parsed); err != nil {
		t.Fatalf("json response parse: %v: %s", err, jsonResp)
	}
	if parsed["redirected_to"] != wsmailbox.ReplyIDPrefix+targetID {
		t.Fatalf("json redirected_to = %v, want %s", parsed["redirected_to"], wsmailbox.ReplyIDPrefix+targetID)
	}
	if got := recvEnvelopes(t, s, 14, targetKey); len(got) != 1 || !strings.Contains(got[0].Content, "second message") {
		t.Fatalf("second redirected message not delivered: %#v", got)
	}
	if got := recvEnvelopes(t, s, 15, senderKey); len(got) != 0 {
		t.Fatalf("duplicate nudge emitted for same (sender, source): %#v", got)
	}

	// Verify sender's reply_id queue saw no spurious entry for sourceID and
	// that a non-redirected JSON send omits redirected_to.
	plainJSON := callToolWithKey(t, s, 16, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + targetID,
		"content": "direct message",
		"format":  "json",
	})
	var plainParsed map[string]any
	if err := json.Unmarshal([]byte(plainJSON), &plainParsed); err != nil {
		t.Fatalf("plain json parse: %v: %s", err, plainJSON)
	}
	if _, has := plainParsed["redirected_to"]; has {
		t.Fatalf("non-redirected json send unexpectedly included redirected_to: %s", plainJSON)
	}
	_ = senderID
}

func TestMailboxRedirectChainResolvesToFinalTarget(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)
	keyA := mailboxLogin(t, s, 2, root)
	keyB := mailboxLogin(t, s, 3, root)
	keyC := mailboxLogin(t, s, 4, root)

	idA, idB, idC := wsmailbox.ReplyID(keyA), wsmailbox.ReplyID(keyB), wsmailbox.ReplyID(keyC)
	host.redirects[idA] = idB
	host.redirects[idB] = idC

	resp := callToolWithKey(t, s, 10, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + idA,
		"content": "follow chain",
	})
	if !strings.Contains(resp, "redirected_to: "+wsmailbox.ReplyIDPrefix+idC) {
		t.Fatalf("expected redirected_to %s, got %s", idC, resp)
	}
	for name, id := range map[string]string{"A": idA, "B": idB} {
		if q, err := s.mailboxPaths().Store().ReplyQueue(id); err != nil || len(q) != 0 {
			t.Fatalf("intermediate/source queue %s = %#v, err=%v; want empty", name, q, err)
		}
	}
	gotC := recvEnvelopes(t, s, 11, keyC)
	if len(gotC) != 1 || !strings.Contains(gotC[0].Content, "follow chain") {
		t.Fatalf("C received %#v, want 1 chained message", gotC)
	}
	nudges := recvEnvelopes(t, s, 12, senderKey)
	if len(nudges) != 1 || !strings.Contains(nudges[0].Content, wsmailbox.ReplyIDPrefix+idA) || !strings.Contains(nudges[0].Content, wsmailbox.ReplyIDPrefix+idC) {
		t.Fatalf("sender nudge = %#v, want id:%s -> id:%s", nudges, idA, idC)
	}
}

func TestMailboxRedirectCycleRejectedAndNothingEnqueued(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)
	keyA := mailboxLogin(t, s, 2, root)
	keyB := mailboxLogin(t, s, 3, root)

	idA, idB := wsmailbox.ReplyID(keyA), wsmailbox.ReplyID(keyB)
	host.redirects[idA] = idB
	host.redirects[idB] = idA

	raw := callToolOnce(t, s, 10, "mailbox.send", map[string]any{
		"session_key": senderKey,
		"to":          wsmailbox.ReplyIDPrefix + idA,
		"content":     "should fail cycle",
	})
	if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "redirect cycle") {
		t.Fatalf("expected redirect cycle error, got %s", raw)
	}
	for _, id := range []string{idA, idB, wsmailbox.ReplyID(senderKey)} {
		if q, err := s.mailboxPaths().Store().ReplyQueue(id); err != nil || len(q) != 0 {
			t.Fatalf("queue %s unexpectedly non-empty after cycle error: %#v", id, q)
		}
	}
	if drained := host.drainedIDs(); len(drained) != 0 {
		t.Fatalf("DrainDeadBindingMail called on rejected cycle: %v", drained)
	}
}

func TestMailboxRedirectHopCapBoundary(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)

	// Mint 10 sessions: r0 -> r1 -> ... -> r8 (8 hops, allowed) and
	// adding r8 -> r9 makes 9 hops (rejected).
	keys := make([]string, 10)
	ids := make([]string, 10)
	for i := range keys {
		keys[i] = mailboxLogin(t, s, 2+i, root)
		ids[i] = wsmailbox.ReplyID(keys[i])
	}
	for i := 0; i < maxRedirectHops; i++ {
		host.redirects[ids[i]] = ids[i+1]
	}

	// 8 hops succeeds and lands on ids[8].
	okResp := callToolWithKey(t, s, 20, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + ids[0],
		"content": "eight hops ok",
	})
	if !strings.Contains(okResp, "redirected_to: "+wsmailbox.ReplyIDPrefix+ids[maxRedirectHops]) {
		t.Fatalf("8-hop chain failed: %s", okResp)
	}
	if got := recvEnvelopes(t, s, 21, keys[maxRedirectHops]); len(got) != 1 || !strings.Contains(got[0].Content, "eight hops ok") {
		t.Fatalf("ids[8] got %#v, want 1 message", got)
	}
	// Drain sender's nudge from the 8-hop send.
	_ = recvEnvelopes(t, s, 22, senderKey)

	// Add 9th hop: r8 -> r9; now r0 -> ... -> r9 must be rejected with nothing enqueued.
	host.redirects[ids[maxRedirectHops]] = ids[maxRedirectHops+1]
	errRaw := callToolOnce(t, s, 23, "mailbox.send", map[string]any{
		"session_key": senderKey,
		"to":          wsmailbox.ReplyIDPrefix + ids[0],
		"content":     "nine hops rejected",
	})
	if !toolIsError(t, errRaw) || !strings.Contains(toolText(t, errRaw), fmt.Sprintf("exceeded %d hops", maxRedirectHops)) {
		t.Fatalf("expected hop-cap error for 9-hop chain, got %s", errRaw)
	}
	for i, id := range ids {
		if q, err := s.mailboxPaths().Store().ReplyQueue(id); err != nil || len(q) != 0 {
			t.Fatalf("queue ids[%d]=%s unexpectedly non-empty after hop-cap error: %#v", i, id, q)
		}
	}
}

func TestMailboxRedirectSlugOwnerRedirectsToTargetReplyQueue(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	initGit(t, root)

	// Alice owns alice@worktree; Alice moves to target.
	t.Setenv(envMailbox, "alice@worktree")
	aliceSrv := NewServer(root, "test")
	aliceKey := mailboxLogin(t, aliceSrv, 1, root)
	aliceID := wsmailbox.ReplyID(aliceKey)

	// Target session (in destination workspace).
	t.Setenv(envMailbox, "")
	targetSrv := NewServer(root, "test")
	targetKey := mailboxLogin(t, targetSrv, 2, root)
	targetID := wsmailbox.ReplyID(targetKey)

	// Sender owns a worktree-scoped slug bob@worktree (must fall back to reply_to: id:
	// when redirected off the worktree named queue onto target's reply-id queue).
	t.Setenv(envMailbox, "bob@worktree")
	senderSrv := NewServer(root, "test")
	senderKey := mailboxLogin(t, senderSrv, 3, root)
	senderID := wsmailbox.ReplyID(senderKey)

	host := &fakeMailRedirectHost{
		redirects: map[string]string{aliceID: targetID},
		retired:   map[string]bool{},
		holds:     map[string]*wsagent.CollectionMailHold{},
	}
	senderSrv.agents = host
	senderSrv.callerBinding = fakeMailRedirectCallerBinding{host: host}

	resp := callToolWithKey(t, senderSrv, 10, senderKey, "mailbox.send", map[string]any{
		"to":      "alice@worktree",
		"content": "to moved slug",
	})
	if !strings.Contains(resp, "redirected_to: "+wsmailbox.ReplyIDPrefix+targetID) {
		t.Fatalf("slug redirect response missing redirected_to: %s", resp)
	}
	if !strings.Contains(resp, "reply_to: "+wsmailbox.ReplyIDPrefix+senderID) {
		t.Fatalf("slug redirect should stamp reply_to for worktree-scoped sender: %s", resp)
	}

	// Named queue alice@worktree must stay empty; target reply queue gets the mail.
	worktreePath, err := senderSrv.resolveMailboxScope(wsmailbox.ScopeWorktree, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, q, err := senderSrv.mailboxPaths().Store().NamedQueue(worktreePath, "alice"); err != nil || len(q) != 0 {
		t.Fatalf("named queue alice@worktree = %#v, err=%v; want empty", q, err)
	}
	gotTarget := recvEnvelopes(t, targetSrv, 11, targetKey)
	if len(gotTarget) != 1 || !strings.Contains(gotTarget[0].Content, "to moved slug") {
		t.Fatalf("target got %#v, want redirected slug mail", gotTarget)
	}
	if gotTarget[0].From != "" || gotTarget[0].ReplyTo != wsmailbox.ReplyIDPrefix+senderID {
		t.Fatalf("redirected slug envelope stamps = from:%q reply_to:%q, want reply_to %s", gotTarget[0].From, gotTarget[0].ReplyTo, wsmailbox.ReplyIDPrefix+senderID)
	}

	// CollectionMail and DrainDeadBindingMail ran against targetID.
	if drained := host.drainedIDs(); len(drained) != 1 || drained[0] != targetID {
		t.Fatalf("DrainDeadBindingMail = %v, want [%s]", drained, targetID)
	}
	host.mu.Lock()
	holdCalls := append([]string(nil), host.holdCalls...)
	host.mu.Unlock()
	if len(holdCalls) != 1 || holdCalls[0] != targetID {
		t.Fatalf("CollectionMail = %v, want [%s]", holdCalls, targetID)
	}

	// Sender received one system redirect nudge naming aliceID -> targetID.
	nudges := recvEnvelopes(t, senderSrv, 12, senderKey)
	if len(nudges) != 1 || nudges[0].Label != wsmailbox.SystemLabel ||
		!strings.Contains(nudges[0].Content, wsmailbox.ReplyIDPrefix+aliceID) ||
		!strings.Contains(nudges[0].Content, wsmailbox.ReplyIDPrefix+targetID) {
		t.Fatalf("sender nudge = %#v, want system nudge %s -> %s", nudges, aliceID, targetID)
	}
}

func TestMailboxRedirectFanOutDedupeAndGroupRecipients(t *testing.T) {
	f := newFanOutFixture(t)
	movedA := mailboxLogin(t, f.dave, 10, f.root)
	movedB := mailboxLogin(t, f.dave, 11, f.root)
	targetID := wsmailbox.ReplyID(f.daveKey)
	idA := wsmailbox.ReplyID(movedA)
	idB := wsmailbox.ReplyID(movedB)
	aliceID := wsmailbox.ReplyID(f.aliceKey)

	host := &fakeMailRedirectHost{
		redirects: map[string]string{
			idA:     targetID,
			idB:     targetID,
			aliceID: targetID,
		},
		retired: map[string]bool{},
	}
	f.sender.agents = host
	f.sender.callerBinding = fakeMailRedirectCallerBinding{host: host}

	// Fan-out targets idA (-> target), idB (-> target), target directly,
	// alice@worktree (owner -> target), and bob@worktree (non-redirected).
	raw := callToolWithKey(t, f.sender, 20, f.workerKey, "mailbox.send", map[string]any{
		"to":      []any{wsmailbox.ReplyIDPrefix + idA, wsmailbox.ReplyIDPrefix + idB, f.daveAddr, "alice@worktree"},
		"cc":      []any{"bob@worktree"},
		"content": "fan-out redirect dedupe",
		"format":  "json",
	})
	var receipt struct {
		Delivered []mailboxFanOutResult `json:"delivered"`
		Failed    []mailboxFanOutResult `json:"failed"`
	}
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		t.Fatalf("parse fan-out JSON: %v: %s", err, raw)
	}
	if len(receipt.Failed) != 0 || len(receipt.Delivered) != 5 {
		t.Fatalf("unexpected fan-out receipt: delivered=%#v failed=%#v", receipt.Delivered, receipt.Failed)
	}
	byAddr := map[string]mailboxFanOutResult{}
	for _, r := range receipt.Delivered {
		byAddr[r.Address] = r
	}
	for _, redirAddr := range []string{wsmailbox.ReplyIDPrefix + idA, wsmailbox.ReplyIDPrefix + idB, "alice@worktree"} {
		if byAddr[redirAddr].RedirectedTo != f.daveAddr {
			t.Fatalf("recipient %s redirected_to = %q, want %q", redirAddr, byAddr[redirAddr].RedirectedTo, f.daveAddr)
		}
	}
	if byAddr[f.daveAddr].RedirectedTo != "" || byAddr["bob@worktree"].RedirectedTo != "" {
		t.Fatalf("non-redirected recipients unexpectedly marked redirected: %#v", byAddr)
	}

	// Target (dave) must receive EXACTLY ONE deduplicated copy, and bob gets 1 copy.
	daveEnvs := recvEnvelopes(t, f.dave, 21, f.daveKey)
	if len(daveEnvs) != 1 || !strings.Contains(daveEnvs[0].Content, "fan-out redirect dedupe") {
		t.Fatalf("target received %d copies (want 1 deduplicated copy): %#v", len(daveEnvs), daveEnvs)
	}
	bobEnvs := recvEnvelopes(t, f.bob, 22, f.bobKey)
	if len(bobEnvs) != 1 {
		t.Fatalf("bob received %d copies, want 1", len(bobEnvs))
	}

	// Group marker reflects 2 deduplicated public recipients (dave + bob),
	// and target (dave) is authorized to inspect mailbox.recipients.
	_, gid := fanOutMarker(t, daveEnvs[0].Content, false, 2)
	groupRaw := callToolWithKey(t, f.dave, 23, f.daveKey, "mailbox.recipients", map[string]any{"id": gid, "format": "json"})
	if !strings.Contains(groupRaw, f.daveAddr) || !strings.Contains(groupRaw, "bob@worktree") {
		t.Fatalf("target could not read redirected fan-out group %s: %s", gid, groupRaw)
	}

	// Sender received one nudge per distinct redirected source (idA, idB, aliceID).
	nudges := recvEnvelopes(t, f.sender, 24, f.workerKey)
	if len(nudges) != 3 {
		t.Fatalf("sender received %d nudges, want 3 (for idA, idB, aliceID): %#v", len(nudges), nudges)
	}

	// Partial failure: a cycle on one fan-out recipient fails that copy while
	// still delivering to a valid redirected recipient in the same send.
	cycleKey := mailboxLogin(t, f.dave, 25, f.root)
	cycleID := wsmailbox.ReplyID(cycleKey)
	host.redirects[cycleID] = cycleID
	partialRaw := callToolWithKey(t, f.sender, 26, f.workerKey, "mailbox.send", map[string]any{
		"to":      []any{wsmailbox.ReplyIDPrefix + cycleID, wsmailbox.ReplyIDPrefix + idA},
		"content": "partial fan-out",
		"format":  "json",
	})
	var partial struct {
		Delivered []mailboxFanOutResult `json:"delivered"`
		Failed    []mailboxFanOutResult `json:"failed"`
	}
	if err := json.Unmarshal([]byte(partialRaw), &partial); err != nil {
		t.Fatalf("parse partial fan-out JSON: %v: %s", err, partialRaw)
	}
	if len(partial.Delivered) != 1 || partial.Delivered[0].RedirectedTo != f.daveAddr ||
		len(partial.Failed) != 1 || !strings.Contains(partial.Failed[0].Error, "redirect cycle") {
		t.Fatalf("partial fan-out = %#v, want 1 redirected delivered and 1 cycle failed", partial)
	}
	if q, err := f.sender.mailboxPaths().Store().ReplyQueue(cycleID); err != nil || len(q) != 0 {
		t.Fatalf("cycle queue non-empty: %#v err=%v", q, err)
	}
	if got := recvEnvelopes(t, f.dave, 27, f.daveKey); len(got) != 1 || !strings.Contains(got[0].Content, "partial fan-out") {
		t.Fatalf("partial fan-out target got %#v, want 1 message", got)
	}
}

func TestMailboxRedirectSlugOwnerCycleRejected(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	initGit(t, root)

	t.Setenv(envMailbox, "alice@worktree")
	aliceSrv := NewServer(root, "test")
	aliceKey := mailboxLogin(t, aliceSrv, 1, root)
	aliceID := wsmailbox.ReplyID(aliceKey)

	t.Setenv(envMailbox, "")
	senderSrv := NewServer(root, "test")
	senderKey := mailboxLogin(t, senderSrv, 2, root)
	host := &fakeMailRedirectHost{
		redirects: map[string]string{aliceID: aliceID},
	}
	senderSrv.agents = host

	raw := callToolOnce(t, senderSrv, 10, "mailbox.send", map[string]any{
		"session_key": senderKey,
		"to":          "alice@worktree",
		"content":     "cycle via slug",
	})
	if !toolIsError(t, raw) || !strings.Contains(toolText(t, raw), "redirect cycle") {
		t.Fatalf("expected redirect cycle error for slug, got %s", raw)
	}
	worktreePath, err := senderSrv.resolveMailboxScope(wsmailbox.ScopeWorktree, root)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, q, err := senderSrv.mailboxPaths().Store().NamedQueue(worktreePath, "alice"); err != nil || len(q) != 0 {
		t.Fatalf("named queue non-empty after slug cycle rejection: %#v err=%v", q, err)
	}
}

func TestMailboxRedirectNudgeSuppressionMatrix(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)
	sourceKey := mailboxLogin(t, s, 2, root)
	targetKey := mailboxLogin(t, s, 3, root)
	retiredSenderKey := mailboxLogin(t, s, 4, root)

	senderID := wsmailbox.ReplyID(senderKey)
	sourceID := wsmailbox.ReplyID(sourceKey)
	targetID := wsmailbox.ReplyID(targetKey)
	retiredSenderID := wsmailbox.ReplyID(retiredSenderKey)

	host.redirects[sourceID] = targetID
	host.retired[retiredSenderID] = true

	// 1. SystemLabel envelope -> suppressed.
	if posted := s.maybePostMailRedirectNudge(senderKey, root, senderID, sourceID, targetID, wsmailbox.Envelope{
		Label:   wsmailbox.SystemLabel,
		Content: "system notice",
	}); posted {
		t.Fatal("expected nudge suppressed for SystemLabel envelope")
	}

	// 2. Any system-originated envelope (no From and no ReplyTo, even without Label) -> suppressed.
	if posted := s.maybePostMailRedirectNudge(senderKey, root, senderID, sourceID, targetID, wsmailbox.Envelope{
		Content: "senderless system message",
	}); posted {
		t.Fatal("expected nudge suppressed for senderless system envelope")
	}

	// 3. Other system label (e.g. agent report) -> suppressed.
	if posted := s.maybePostMailRedirectNudge(senderKey, root, senderID, sourceID, targetID, wsmailbox.Envelope{
		Label:   "agent:worker",
		Content: "worker turn report",
	}); posted {
		t.Fatal("expected nudge suppressed for labeled system envelope")
	}

	// 4. Content that is itself a redirect nudge (both raw and lead-note-stamped via mailbox.send) -> suppressed.
	nudgeText := formatMailRedirectNudge(sourceID, targetID)
	callToolWithKey(t, s, 10, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": nudgeText,
	})
	if q, err := s.mailboxPaths().Store().ReplyQueue(senderID); err != nil || len(q) != 0 {
		t.Fatalf("expected nudge suppressed when forwarding nudge content, sender queue=%#v err=%v", q, err)
	}
	// Drain target so queue stays clean.
	_ = recvEnvelopes(t, s, 11, targetKey)

	// 5. Empty sender reply-id -> suppressed.
	if posted := s.maybePostMailRedirectNudge(senderKey, root, "", sourceID, targetID, wsmailbox.Envelope{
		ReplyTo: wsmailbox.ReplyIDPrefix + senderID,
		Content: "hi",
	}); posted {
		t.Fatal("expected nudge suppressed for empty sender reply-id")
	}

	// 6. Self: sender == target -> suppressed (even via real mailbox.send).
	callToolWithKey(t, s, 12, targetKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "self send to own previous id",
	})
	targetMsgs := recvEnvelopes(t, s, 13, targetKey)
	if len(targetMsgs) != 1 || targetMsgs[0].Label == wsmailbox.SystemLabel {
		t.Fatalf("expected only the delivered message and no self-nudge on target, got %#v", targetMsgs)
	}

	// 7. sender == source -> suppressed (even via real mailbox.send).
	callToolWithKey(t, s, 14, sourceKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "source sending to itself",
	})
	if q, err := s.mailboxPaths().Store().ReplyQueue(sourceID); err != nil || len(q) != 0 {
		t.Fatalf("expected no nudge on source when sender == source, got %#v err=%v", q, err)
	}
	_ = recvEnvelopes(t, s, 15, targetKey)

	// 8. Retired sender (RetiredByMove == true) -> suppressed.
	callToolWithKey(t, s, 16, retiredSenderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "from retired sender",
	})
	if q, err := s.mailboxPaths().Store().ReplyQueue(retiredSenderID); err != nil || len(q) != 0 {
		t.Fatalf("expected no nudge for retired sender, got %#v err=%v", q, err)
	}
	_ = recvEnvelopes(t, s, 17, targetKey)

	// Confirm none of the suppressed attempts consumed the (sender, source) dedupe slot:
	// an ordinary send from senderID to sourceID still emits its one nudge now.
	callToolWithKey(t, s, 18, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "ordinary message after suppressions",
	})
	nudges := recvEnvelopes(t, s, 19, senderKey)
	if len(nudges) != 1 || nudges[0].Label != wsmailbox.SystemLabel {
		t.Fatalf("ordinary send after suppressions should emit 1 nudge, got %#v", nudges)
	}
}

func TestMailboxRedirectNoopWhenHostLacksMailRedirect(t *testing.T) {
	setupMailboxTestEnv(t)
	root := t.TempDir()
	initGit(t, root)

	for _, tc := range []struct {
		name   string
		agents AgentHost
	}{
		{"nil_agents", nil},
		{"plain_agents_without_redirect", plainAgentsHost{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewServer(root, "test")
			s.agents = tc.agents
			senderKey := mailboxLogin(t, s, 1, root)
			destKey := mailboxLogin(t, s, 2, root)
			destID := wsmailbox.ReplyID(destKey)

			resp := callToolWithKey(t, s, 3, senderKey, "mailbox.send", map[string]any{
				"to":      wsmailbox.ReplyIDPrefix + destID,
				"content": "plain delivery",
			})
			if strings.Contains(resp, "redirected_to") {
				t.Fatalf("unexpected redirect note without MailRedirect host: %s", resp)
			}
			got := recvEnvelopes(t, s, 4, destKey)
			if len(got) != 1 || !strings.Contains(got[0].Content, "plain delivery") {
				t.Fatalf("dest got %#v, want 1 plain message", got)
			}
		})
	}
}

func TestMailboxRedirectFallbackToCallerBinding(t *testing.T) {
	// Forwarding worker connections have s.agents == nil and reach the runner
	// through s.callerBinding (cmd/ws-mcp/proxy.go).
	root, s, host := newMailboxRedirectFixture(t)
	s.agents = nil // force callerBinding fallback

	senderKey := mailboxLogin(t, s, 1, root)
	sourceKey := mailboxLogin(t, s, 2, root)
	targetKey := mailboxLogin(t, s, 3, root)
	sourceID := wsmailbox.ReplyID(sourceKey)
	targetID := wsmailbox.ReplyID(targetKey)
	host.redirects[sourceID] = targetID

	resp := callToolWithKey(t, s, 10, senderKey, "mailbox.send", map[string]any{
		"to":      wsmailbox.ReplyIDPrefix + sourceID,
		"content": "from forwarding worker",
	})
	if !strings.Contains(resp, "redirected_to: "+wsmailbox.ReplyIDPrefix+targetID) {
		t.Fatalf("callerBinding fallback did not redirect: %s", resp)
	}
	if got := recvEnvelopes(t, s, 11, targetKey); len(got) != 1 || !strings.Contains(got[0].Content, "from forwarding worker") {
		t.Fatalf("target got %#v, want redirected worker mail", got)
	}
	if drained := host.drainedIDs(); len(drained) != 1 || drained[0] != targetID {
		t.Fatalf("callerBinding DrainDeadBindingMail = %v, want [%s]", drained, targetID)
	}
	if nudges := recvEnvelopes(t, s, 12, senderKey); len(nudges) != 1 || nudges[0].Label != wsmailbox.SystemLabel {
		t.Fatalf("expected 1 nudge via callerBinding fallback, got %#v", nudges)
	}
}

func TestMailboxRedirectNudgeSetBoundedAndConcurrent(t *testing.T) {
	// Verify bounded cap reset without O(N) scanning.
	var set mailRedirectNudgeSet
	for i := 0; i < mailRedirectNudgeCap; i++ {
		if !set.claim("sender", fmt.Sprintf("src%d", i)) {
			t.Fatalf("claim failed at %d before cap", i)
		}
	}
	if set.claim("sender", "src0") {
		t.Fatal("expected duplicate claim to be rejected before reset")
	}
	// Next distinct key triggers clear-on-full and stores itself.
	if !set.claim("sender", "overflow") {
		t.Fatal("expected overflow claim to succeed after clear")
	}
	if len(set.seen) != 1 {
		t.Fatalf("seen len = %d after cap clear, want 1", len(set.seen))
	}

	// Concurrent sends from the same sender to the same redirected source must
	// deliver every message to target and post strictly one nudge under -race.
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)
	sourceKey := mailboxLogin(t, s, 2, root)
	targetKey := mailboxLogin(t, s, 3, root)
	sourceID := wsmailbox.ReplyID(sourceKey)
	targetID := wsmailbox.ReplyID(targetKey)
	host.redirects[sourceID] = targetID

	const workers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			resp := s.handleMailboxSend(json.RawMessage(fmt.Sprintf("%d", 100+idx)), map[string]any{
				"session_key": senderKey,
				"to":          wsmailbox.ReplyIDPrefix + sourceID,
				"content":     fmt.Sprintf("concurrent-%d", idx),
				"format":      "json",
			})
			if resp.Error != nil {
				errs <- fmt.Errorf("worker %d rpc error: %v", idx, resp.Error)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	gotTarget := recvEnvelopes(t, s, 200, targetKey)
	if len(gotTarget) != workers {
		t.Fatalf("target received %d concurrent messages, want %d", len(gotTarget), workers)
	}
	nudges := recvEnvelopes(t, s, 201, senderKey)
	if len(nudges) != 1 || nudges[0].Label != wsmailbox.SystemLabel {
		t.Fatalf("concurrent redirected sends emitted %d nudges, want exactly 1: %#v", len(nudges), nudges)
	}
}

// TestMailboxRedirectResolvedInsideSendTx pins that a reply-id send validates
// its Move redirect inside its enqueue transaction: a send that started
// before the redirect was recorded, but whose enqueue runs after the Move
// moved the source's mail, lands at the destination instead of stranding in
// the already drained source queue.
func TestMailboxRedirectResolvedInsideSendTx(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	senderKey := mailboxLogin(t, s, 1, root)
	sourceKey := mailboxLogin(t, s, 2, root)
	targetKey := mailboxLogin(t, s, 3, root)
	sourceID := wsmailbox.ReplyID(sourceKey)
	targetID := wsmailbox.ReplyID(targetKey)

	entry, found := s.lookupSession(senderKey)
	if !found {
		t.Fatal("sender session not found")
	}
	addr, err := wsmailbox.ParseAddress(wsmailbox.ReplyIDPrefix + sourceID)
	if err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	s.mailbox.sendTxHook = func() {
		enterOnce.Do(func() {
			close(entered)
			<-release
		})
	}
	releaseSend := sync.OnceFunc(func() { close(release) })

	type sendResult struct {
		d   mailboxDelivery
		err error
	}
	done := make(chan sendResult, 1)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		d, err := s.deliverMailboxCopy(senderKey, entry, s.mailboxSendIdentity(senderKey, entry), addr, "raced send", mailboxNowString())
		done <- sendResult{d: d, err: err}
	}()
	t.Cleanup(func() {
		releaseSend()
		<-joined
	})

	// The send is past its start, before its enqueue transaction, with no
	// redirect recorded yet.
	wstestutil.WaitSignal(t, "send reached its enqueue transaction", entered)

	// The Move records its redirect, then moves the source's mail.
	host.mu.Lock()
	host.redirects[sourceID] = targetID
	host.retired[sourceID] = true
	host.gen++
	host.mu.Unlock()
	if err := (&LeadMailbox{server: s}).TransferMail("", sourceID, targetID, nil); err != nil {
		t.Fatalf("TransferMail: %v", err)
	}

	releaseSend()
	res := <-done
	if res.err != nil {
		t.Fatalf("send: %v", res.err)
	}
	if !res.d.redirected || res.d.redirectSource != sourceID || res.d.redirectTarget != targetID || res.d.targetReplyID != targetID {
		t.Fatalf("delivery = %+v, want redirected %s -> %s", res.d, sourceID, targetID)
	}
	if q, err := s.mailboxPaths().Store().ReplyQueue(sourceID); err != nil || len(q) != 0 {
		t.Fatalf("source queue = %#v, err=%v; want empty", q, err)
	}
	got := recvEnvelopes(t, s, 10, targetKey)
	if len(got) != 1 || !strings.Contains(got[0].Content, "raced send") {
		t.Fatalf("target received %#v, want the raced send", got)
	}
}

func TestMailboxRedirectValidatesSlugOwnerAfterPrefetch(t *testing.T) {
	f := newFanOutFixture(t)
	s := f.sender
	path, err := s.resolveMailboxScope(wsmailbox.ScopeWorktree, f.root)
	if err != nil {
		t.Fatal(err)
	}
	oldID, nextID := wsmailbox.ReplyID(f.aliceKey), wsmailbox.ReplyID(f.bobKey)
	targetID := wsmailbox.ReplyID(f.daveKey)
	// Use a hyphenated sentinel because generated EFF reply IDs are lowercase words without hyphens (avoiding substring collisions like "stalemate"/"staleness").
	s.agents = &fakeMailRedirectHost{redirects: map[string]string{oldID: "stale-owner-target", nextID: targetID}}
	s.mailbox.sendTxHook = func() {
		err := s.mailboxPaths().Store().WithLock(path, func(store *wsmailbox.StoreFile) error {
			p := store.Presence["alice"]
			p.Owner = f.bobKey
			store.Presence["alice"] = p
			return nil
		})
		if err != nil {
			t.Error(err)
		}
	}
	raw := callToolWithKey(t, s, 10, f.workerKey, "mailbox.send", map[string]any{"to": "alice@worktree", "content": "changed owner"})
	if !strings.Contains(raw, f.daveAddr) || strings.Contains(raw, "stale-owner-target") {
		t.Fatalf("stale owner in receipt: %s", raw)
	}
	if q, err := s.mailboxPaths().Store().ReplyQueue("stale-owner-target"); err != nil || len(q) != 0 {
		t.Fatalf("stale owner got %v, err %v", q, err)
	}
	if got := recvEnvelopes(t, f.dave, 11, f.daveKey); len(got) != 1 {
		t.Fatalf("new owner target got %v", got)
	}
	if got := recvEnvelopes(t, s, 12, f.workerKey); len(got) != 1 || !strings.Contains(got[0].Content, nextID) || strings.Contains(got[0].Content, oldID) {
		t.Fatalf("wrong owner nudge: %v", got)
	}
}

func TestMailboxRedirectFanOutMoveBetweenCopies(t *testing.T) {
	root, s, host := newMailboxRedirectFixture(t)
	sender := mailboxLogin(t, s, 1, root)
	first := wsmailbox.ReplyID(mailboxLogin(t, s, 2, root))
	last := mailboxLogin(t, s, 3, root)
	dst := wsmailbox.ReplyID(last)
	host.redirects["alias"] = first
	copies := 0
	s.mailbox.sendTxHook = func() {
		copies++
		if copies != 2 {
			return
		}
		host.mu.Lock()
		host.redirects[first] = dst
		host.gen++
		host.mu.Unlock()
		if err := (&LeadMailbox{server: s}).TransferMail("", first, dst, nil); err != nil {
			t.Error(err)
		}
	}
	raw := callToolWithKey(t, s, 4, sender, "mailbox.send", map[string]any{"to": []string{"id:" + first, "id:alias"}, "content": "one copy"})
	if !strings.Contains(raw, "redirected_to: id:"+dst) {
		t.Fatalf("missing final recipient: %s", raw)
	}
	if got := recvEnvelopes(t, s, 5, last); len(got) != 1 {
		t.Fatalf("expected one transferred copy, got %v", got)
	}
}
