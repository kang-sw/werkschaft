package wsagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgyShardAccountSlotIsolation(t *testing.T) {
	t.Parallel()

	regDir := wstestutil.CanonicalTempDir(t)
	slotADir := filepath.Join(regDir, "slot-a")
	slotBDir := filepath.Join(regDir, "slot-b")
	writeTestAgyAuth(t, slotADir, "ya29.slot-a")
	writeTestAgyAuth(t, slotBDir, "ya29.slot-b")

	reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
	wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendAgy, Label: "Slot A", ConfigDir: slotADir, Managed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Slot B", ConfigDir: slotBDir, Managed: true}); err != nil {
		t.Fatal(err)
	}

	h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
		opts.AccountSlots = reg
	})

	if err := reg.SetActive(BackendAgy, "slot-a"); err != nil {
		t.Fatal(err)
	}
	idA1, holderA1 := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	idA2, holderA2 := spawnAgyShardWorker(t, h, leadParent.ReplyID)

	if err := reg.SetActive(BackendAgy, "slot-b"); err != nil {
		t.Fatal(err)
	}
	idB1, holderB1 := spawnAgyShardWorker(t, h, leadParent.ReplyID)

	keyA1, ok := shardHost.shardKeyFor(holderA1)
	if !ok {
		t.Fatalf("missing ShardKey for %s", holderA1)
	}
	keyA2, ok := shardHost.shardKeyFor(holderA2)
	if !ok {
		t.Fatalf("missing ShardKey for %s", holderA2)
	}
	keyB1, ok := shardHost.shardKeyFor(holderB1)
	if !ok {
		t.Fatalf("missing ShardKey for %s", holderB1)
	}

	if keyA1 != keyA2 {
		t.Fatalf("same-slot workers got distinct ShardKeys: %+v vs %+v", keyA1, keyA2)
	}
	if keyA1.Slot != "slot-a" || keyB1.Slot != "slot-b" {
		t.Fatalf("unexpected slot bindings: keyA1=%+v keyB1=%+v", keyA1, keyB1)
	}
	if keyA1.Profile == keyB1.Profile {
		t.Fatalf("distinct slots shared Profile hash %q", keyA1.Profile)
	}

	recA1, recA2, recB1 := h.record(idA1), h.record(idA2), h.record(idB1)
	if recA1.HostPID == 0 || recA1.HostPID != recA2.HostPID {
		t.Fatalf("same-slot workers did not share HostPID: recA1=%d recA2=%d", recA1.HostPID, recA2.HostPID)
	}
	if recB1.HostPID == 0 || recB1.HostPID == recA1.HostPID {
		t.Fatalf("distinct slots shared HostPID %d (slot-b=%d)", recA1.HostPID, recB1.HostPID)
	}

	spB := shardHost.spawned(holderB1)
	if !slices.Contains(spB.Argv, wscred.AgyGeminiDir(slotBDir)) || slices.Contains(spB.Argv, wscred.AgyGeminiDir(slotADir)) {
		t.Fatalf("slot-b worker argv wrong gemini-dir: %v", spB.Argv)
	}
	if spB.Env[agyFileTokenStorageEnv] != "1" {
		t.Fatalf("slot-b worker missing %s=1", agyFileTokenStorageEnv)
	}
}

func TestAgyShard429QuotaExhaustionAndTokenRevoke(t *testing.T) {
	t.Parallel()

	regDir := wstestutil.CanonicalTempDir(t)
	slotBDir := filepath.Join(regDir, "slot-b")
	writeTestAgyAuth(t, slotBDir, "ya29.slot-b")
	reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
	wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Slot B", ConfigDir: slotBDir, Managed: true}); err != nil {
		t.Fatal(err)
	}

	h, _, shardHost, got := newAgyShardHarness(t, true, func(opts *Options) {
		opts.AccountSlots = reg
		opts.Now = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
		opts.RestoreBundle = func(_, _, wsKey string, cause RestoreCause, _ []AgentChild) (string, error) {
			return fmt.Sprintf("<ws-restore cause=%q>\nkey=%s\n</ws-restore>\n", cause, wsKey), nil
		}
	})

	id, holderA := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	if !strings.HasPrefix(holderA, "gs-") {
		t.Fatalf("expected gs- holder, got %q", holderA)
	}
	before := h.record(id)
	tokA := before.MCPToken
	if tokA == "" {
		t.Fatal("initial worker missing MCPToken")
	}
	if _, _, ok := h.runner.ResolveMCPToken(tokA); !ok {
		t.Fatal("initial MCPToken failed to resolve")
	}

	// Emit 429 quota error on prompt 1 in slot default.
	promptA := agyPromptIDs(h, holderA)[0]
	shardHost.out(holderA, jsonLine(map[string]any{
		"jsonrpc": "2.0",
		"id":      promptA,
		"error": map[string]any{
			"code":    429,
			"message": "rate limit exceeded",
		},
	}))

	wstestutil.Wait(t, "sharded worker exhaustion mail", func() (bool, string) {
		return len(got.lead()) == 1, fmt.Sprintf("mail=%d", len(got.lead()))
	})
	// Join event processing before checking that no continuation was scheduled.
	if !h.runner.conv(id).do(func() {}) {
		t.Fatal("worker loop ended before quota settlement")
	}
	rec := h.record(id)
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || !strings.Contains(h.state(id).Error, "rate limit exceeded") {
		t.Fatalf("unexpected exhaustion result: %+v", rec)
	}
	if rec.AccountSlotID != before.AccountSlotID || rec.PendingAccountSlotID != before.PendingAccountSlotID || rec.QuotaContinuation != nil || h.state(id).QuotaContinuation != nil {
		t.Fatalf("worker switched slots or scheduled continuation: %+v", rec)
	}
	if rec.HolderID != holderA || len(shardHost.launches()) != 1 || len(agyPromptIDs(h, holderA)) != 1 {
		t.Fatalf("worker relaunched or replayed: record=%+v launches=%+v", rec, shardHost.launches())
	}
	mail := got.lead()[0]
	if mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || !strings.Contains(mail.env.Content, "rate limit exceeded") {
		t.Fatalf("unexpected exhaustion mail: %+v", mail)
	}
	if _, _, ok := h.runner.ResolveMCPToken(tokA); !ok {
		t.Fatal("held worker token revoked before close")
	}
	if _, err := h.runner.CloseConversation(id); err != nil {
		t.Fatalf("CloseConversation: %v", err)
	}
	wstestutil.Wait(t, "closed worker MCP token revoked", func() (bool, string) {
		_, _, ok := h.runner.ResolveMCPToken(tokA)
		return !ok, "waiting for close to revoke token"
	})
}

func TestAgyShardDrainOnAccountSignedInAndAuthRefresh(t *testing.T) {
	t.Parallel()

	t.Run("account_signed_in_drains_and_preserves_inflight_worker", func(t *testing.T) {
		regDir := wstestutil.CanonicalTempDir(t)
		slotADir := filepath.Join(regDir, "slot-a")
		writeTestAgyAuth(t, slotADir, "ya29.slot-a")
		reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
		wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendAgy, Label: "Slot A", ConfigDir: slotADir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		if err := reg.SetActive(BackendAgy, "slot-a"); err != nil {
			t.Fatal(err)
		}

		h, _, shardHost, got := newAgyShardHarness(t, true, func(opts *Options) {
			opts.AccountSlots = reg
		})

		id1, holder1 := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		key1, _ := shardHost.shardKeyFor(holder1)
		if key1.CredGen != 0 {
			t.Fatalf("initial worker CredGen = %d, want 0", key1.CredGen)
		}

		h.runner.AccountSignedIn(BackendAgy, "slot-a")
		drains := shardHost.drainCalls()
		if len(drains) != 1 || drains[0] != (shardDrainCall{harness: BackendAgy, slot: "slot-a", credGen: 1}) {
			t.Fatalf("DrainShards after AccountSignedIn = %+v, want [{agy slot-a 1}]", drains)
		}
		if shardHost.opCount("stop "+holder1) != 0 {
			t.Fatalf("AccountSignedIn interrupted active shard holder %s", holder1)
		}

		// Spawn worker #2 after sign-in -> must receive CredGen=1 and a distinct host PID.
		id2, holder2 := spawnAgyShardWorker(t, h, leadParent.ReplyID)
		key2, _ := shardHost.shardKeyFor(holder2)
		if key2.CredGen != 1 || key2.Slot != "slot-a" {
			t.Fatalf("post-signin worker ShardKey = %+v, want CredGen=1 Slot=slot-a", key2)
		}
		if h.record(id1).HostPID == h.record(id2).HostPID {
			t.Fatalf("post-signin worker reused drained HostPID %d", h.record(id1).HostPID)
		}

		// In-flight worker #1 completes normally.
		prompt1 := agyPromptIDs(h, holder1)[0]
		shardHost.out(holder1,
			`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"gen0 finished"}}}}`,
			jsonLine(map[string]any{"jsonrpc": "2.0", "id": prompt1, "result": map[string]any{"stopReason": "end_turn"}}),
		)
		wstestutil.Wait(t, "in-flight gen0 worker completed", func() (bool, string) {
			for _, rep := range got.lead() {
				if rep.env.ReplyTo == wsmailbox.ReplyIDPrefix+id1 && h.record(id1).LastTurn != nil && h.record(id1).LastTurn.Result.Status == TurnDone {
					return true, "done"
				}
			}
			return false, "waiting"
		})

		// Blank slot normalizes to default.
		h.runner.AccountSignedIn(BackendAgy, "")
		drains = shardHost.drainCalls()
		if len(drains) != 2 || drains[1] != (shardDrainCall{harness: BackendAgy, slot: wscred.DefaultAccountSlotID, credGen: 1}) {
			t.Fatalf("blank slot DrainShards = %+v", drains)
		}
	})

	t.Run("auth_refresh_login_failure_drains_gen0_unless_signin_already_bumped", func(t *testing.T) {
		regDir := wstestutil.CanonicalTempDir(t)
		slotADir := filepath.Join(regDir, "slot-a")
		slotBDir := filepath.Join(regDir, "slot-b")
		writeTestAgyAuth(t, slotADir, "ya29.slot-a")
		writeTestAgyAuth(t, slotBDir, "ya29.slot-b")
		reg := wscred.NewAccountSlotRegistry(filepath.Join(regDir, wscred.AccountSlotsFileName))
		wstestutil.CloseBeforeTempDir(t, func() error { reg.Close(); return nil })
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-a", Harness: BackendAgy, Label: "Slot A", ConfigDir: slotADir, Managed: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.AddSlot(wscred.AccountSlot{ID: "slot-b", Harness: BackendAgy, Label: "Slot B", ConfigDir: slotBDir, Managed: true}); err != nil {
			t.Fatal(err)
		}

		h, _, shardHost, _ := newAgyShardHarness(t, true, func(opts *Options) {
			opts.AccountSlots = reg
		})

		// Lead A on slot-a settles a turn, then enters NoticeLogin without a prior AccountSignedIn -> AuthRefresh drains gen 0.
		if err := reg.SetActive(BackendAgy, "slot-a"); err != nil {
			t.Fatal(err)
		}
		leadA := h.lead(BackendAgy, LeadOptions{})
		h.send(leadA.ID, "warm leadA")
		holderA := h.holder(leadA.ID)
		eventually(t, "leadA prompt", func() bool { return len(agyPromptIDs(h, holderA)) == 1 })
		promptA := agyPromptIDs(h, holderA)[0]
		shardHost.out(holderA, jsonLine(map[string]any{"jsonrpc": "2.0", "id": promptA, "result": map[string]any{"stopReason": "end_turn"}}))
		h.idle(leadA.ID)
		h.runner.conv(leadA.ID).do(func() {
			c := h.runner.conv(leadA.ID)
			c.setStatus(func() { c.failure = &wslive.Notice{Kind: wslive.NoticeLogin, Text: "login required"} })
		})
		if _, err := h.runner.AuthRefresh(leadA.ID, authRefreshNow, 0); err != nil {
			t.Fatalf("AuthRefresh(leadA): %v", err)
		}
		drains := shardHost.drainCalls()
		if len(drains) != 1 || drains[0] != (shardDrainCall{harness: BackendAgy, slot: "slot-a", credGen: 0}) {
			t.Fatalf("AuthRefresh login-failure DrainShards = %+v, want [{agy slot-a 0}]", drains)
		}

		// Lead B on slot-b where AccountSignedIn already advanced credGen -> AuthRefresh must NOT emit a gen-0 drain.
		if err := reg.SetActive(BackendAgy, "slot-b"); err != nil {
			t.Fatal(err)
		}
		leadB := h.lead(BackendAgy, LeadOptions{})
		h.send(leadB.ID, "warm leadB")
		holderB := h.holder(leadB.ID)
		eventually(t, "leadB prompt", func() bool { return len(agyPromptIDs(h, holderB)) == 1 })
		promptB := agyPromptIDs(h, holderB)[0]
		shardHost.out(holderB, jsonLine(map[string]any{"jsonrpc": "2.0", "id": promptB, "result": map[string]any{"stopReason": "end_turn"}}))
		h.idle(leadB.ID)

		h.runner.AccountSignedIn(BackendAgy, "slot-b")
		if _, err := h.runner.AuthRefresh(leadB.ID, authRefreshNow, 0); err != nil {
			t.Fatalf("AuthRefresh(leadB): %v", err)
		}
		drains = shardHost.drainCalls()
		if len(drains) != 2 || drains[1] != (shardDrainCall{harness: BackendAgy, slot: "slot-b", credGen: 1}) {
			t.Fatalf("expected only AccountSignedIn drain for slot-b (no duplicate gen-0 drain), got %+v", drains)
		}
	})
}

func TestAgyShardSharedCrashNoReplayAndRevokesTokens(t *testing.T) {
	t.Parallel()

	h, _, shardHost, got := newAgyShardHarness(t, true, nil)
	id1, holder1 := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	id2, holder2 := spawnAgyShardWorker(t, h, leadParent.ReplyID)

	rec1, rec2 := h.record(id1), h.record(id2)
	if rec1.HostPID == 0 || rec1.HostPID != rec2.HostPID {
		t.Fatalf("workers not sharing shard HostPID: %d vs %d", rec1.HostPID, rec2.HostPID)
	}
	tok1, tok2 := rec1.MCPToken, rec2.MCPToken
	if _, _, ok := h.runner.ResolveMCPToken(tok1); !ok {
		t.Fatal("tok1 not registered")
	}
	if _, _, ok := h.runner.ResolveMCPToken(tok2); !ok {
		t.Fatal("tok2 not registered")
	}
	if len(agyPromptIDs(h, holder1)) != 1 || len(agyPromptIDs(h, holder2)) != 1 {
		t.Fatalf("unexpected initial prompt counts: h1=%d h2=%d", len(agyPromptIDs(h, holder1)), len(agyPromptIDs(h, holder2)))
	}

	// Simulate shared shard OS process crash fanning out exit=1 to all virtual children.
	shardHost.exit(holder1, 1)
	shardHost.exit(holder2, 1)

	wstestutil.Wait(t, "both crashed shard workers settled TurnFailed", func() (bool, string) {
		reps := got.lead()
		return len(reps) == 2, fmt.Sprintf("reports=%d", len(reps))
	})

	seen := map[string]capturedChildMail{}
	for _, rep := range got.lead() {
		seen[strings.TrimPrefix(rep.env.ReplyTo, wsmailbox.ReplyIDPrefix)] = rep
	}
	for _, id := range []string{id1, id2} {
		// Wait for the worker loop to finish processGone (which revokes the MCP
		// token after settleTurn delivers the TurnFailed report).
		c := h.runner.conv(id)
		if c == nil || !c.do(func() {}) {
			t.Fatalf("worker %s loop ended before processGone completed", id)
		}
		res, ok := seen[id]
		if !ok || h.record(id).LastTurn == nil || h.record(id).LastTurn.Result.Status != TurnFailed {
			t.Fatalf("worker %s result = %+v (present=%v), want TurnFailed", id, res, ok)
		}
		rec := h.record(id)
		if rec.HolderID != "" || rec.HostPID != 0 || rec.TurnOpen {
			t.Fatalf("crashed worker %s record not cleared: %+v", id, rec)
		}
	}

	if _, _, ok := h.runner.ResolveMCPToken(tok1); ok {
		t.Fatal("tok1 remained active after shard crash")
	}
	if _, _, ok := h.runner.ResolveMCPToken(tok2); ok {
		t.Fatal("tok2 remained active after shard crash")
	}
	if launches := shardHost.launches(); len(launches) != 2 {
		t.Fatalf("crashed shard triggered relaunch/replay: launches=%d, want 2", len(launches))
	}
	if spawns, oneshot := shardHost.opCount("spawn "), shardHost.opCount("launch "); spawns != 2 || oneshot != 0 {
		t.Fatalf("crashed shard spawned/launched replacement: spawns=%d launch=%d ops=%v", spawns, oneshot, shardHost.opList())
	}
}

func TestAgyShardRestartMCPRestorationForHeldWorker(t *testing.T) {
	t.Parallel()

	h, _, shardHost, got := newAgyShardHarness(t, true, nil)
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyStallLogCheck, "true", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}

	id, holder := spawnAgyShardWorker(t, h, leadParent.ReplyID)
	if !strings.HasPrefix(holder, "gs-") {
		t.Fatalf("expected gs- shard holder, got %q", holder)
	}
	before := h.record(id)
	tok := before.MCPToken
	wsKey := before.WSKey
	if tok == "" || wsKey == "" {
		t.Fatalf("missing persisted MCPToken/WSKey: %+v", before)
	}
	if _, _, ok := h.runner.ResolveMCPToken(tok); !ok {
		t.Fatal("pre-restart MCPToken failed to resolve")
	}

	// The exact-alias identity chain: the real acpshard host derives
	// ws_<8hex> from the launched Session's reply_id (covered by acpshard
	// unit/live tests; this mock shard host performs no wire rewriting).
	// Pin that the reply_id actually launched with is the pre-restart
	// record's, and below that the restored record/hello after rejoin on
	// the same child still carry it, so the derived alias is unchanged.
	aliasFor := func(replyID string) string {
		sum := sha256.Sum256([]byte("ws-acp-mcp-alias-v1:" + replyID))
		return "ws_" + hex.EncodeToString(sum[:4])
	}
	launchedReplyID := ""
	for _, l := range shardHost.launches() {
		if l.holderID != holder {
			continue
		}
		var sess struct {
			ReplyID string `json:"reply_id"`
		}
		if err := json.Unmarshal(l.launch.Session, &sess); err != nil {
			t.Fatalf("launched Session for %q: %v", holder, err)
		}
		launchedReplyID = sess.ReplyID
	}
	wantAlias := aliasFor(launchedReplyID)
	if launchedReplyID == "" || launchedReplyID != id || launchedReplyID != before.ReplyID {
		t.Fatalf("launched Session.reply_id = %q, want worker/record reply_id %q/%q", launchedReplyID, id, before.ReplyID)
	}
	if !regexp.MustCompile(`^ws_[0-9a-f]{8}$`).MatchString(wantAlias) {
		t.Fatalf("derived alias from launched reply_id = %q, want exact ws_<8hex>", wantAlias)
	}

	// Simulate daemon restart with agy.acp_multiplexer toggled off before restart:
	// held gs- workers must still rejoin, restore MCP, and keep shard stall behavior.
	h.runner.Close()
	h.holders.restart()
	if err := resolver.Set(wsconfig.ItemAgyACPMultiplexer, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	launchesBefore := len(shardHost.launches())

	h.startAt("http://127.0.0.1:1")
	wait(t, "held gs- worker rejoined", h.runner.rejoined)

	if len(shardHost.launches()) != launchesBefore || shardHost.opCount("launch ") != 0 {
		t.Fatalf("restart spawned replacement instead of rejoining gs- worker: launches=%d ops=%v", len(shardHost.launches()), shardHost.opList())
	}

	hello, _, ok := h.runner.ResolveMCPToken(tok)
	if !ok {
		t.Fatal("rejoined gs- worker MCPToken was NOT restored")
	}
	if hello.Conversation != id || hello.Env[EnvAgentSessionKey] != wsKey {
		t.Fatalf("restored ProxyHello = %+v, want Conversation=%q Env[%s]=%q", hello, id, EnvAgentSessionKey, wsKey)
	}
	restored := h.record(id)
	if restored.ReplyID != launchedReplyID || hello.Conversation != launchedReplyID {
		t.Fatalf("restored ReplyID/hello.Conversation = %q/%q, want launched Session.reply_id %q", restored.ReplyID, hello.Conversation, launchedReplyID)
	}
	if restored.MCPToken != tok || restored.WSKey != wsKey || restored.HolderID != holder || h.holder(id) != holder {
		t.Fatalf("rejoined record = (token %q wsKey %q holder %q, live holder %q), want same child %q with restored token/wsKey", restored.MCPToken, restored.WSKey, restored.HolderID, h.holder(id), holder)
	}
	if got := aliasFor(restored.ReplyID); got != wantAlias {
		t.Fatalf("alias derived from restored ReplyID = %q, want %q from launched reply_id", got, wantAlias)
	}

	c := h.runner.conv(id)
	var isShard, silenceEnabled, headerless bool
	if !c.do(func() {
		isShard = c.isShardHolder()
		silenceEnabled = c.silenceTimerEnabled()
		headerless = c.headerlessStall()
	}) {
		t.Fatal("rejoined gs- worker loop ended before state inspection")
	}
	if !isShard {
		t.Fatalf("rejoined gs- worker c.isShardHolder() = false")
	}
	if silenceEnabled {
		t.Fatal("rejoined gs- worker re-enabled silence timer")
	}
	if headerless {
		t.Fatal("rejoined gs- worker ran headerlessStall")
	}

	prompt := agyPromptIDs(h, holder)[0]
	shardHost.out(holder,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"restored shard done"}}}}`,
		jsonLine(map[string]any{"jsonrpc": "2.0", "id": prompt, "result": map[string]any{"stopReason": "end_turn"}}),
	)
	wstestutil.Wait(t, "rejoined gs- worker completed turn", func() (bool, string) {
		for _, rep := range got.lead() {
			if rep.env.ReplyTo == wsmailbox.ReplyIDPrefix+id && h.record(id).LastTurn != nil && h.record(id).LastTurn.Result.Status == TurnDone {
				return true, "done"
			}
		}
		return false, "waiting"
	})
}
