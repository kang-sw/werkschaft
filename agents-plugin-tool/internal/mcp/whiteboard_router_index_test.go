package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

func routerIndexSnapshot(t *testing.T, stores *WhiteboardStores, key string) (string, boardIndexSnapshot) {
	t.Helper()
	raw := stores.RouterBoardIndex(wsmailbox.ReplyID(key))
	var index boardIndexSnapshot
	if raw == "" || len(raw) > 4096 || json.Unmarshal([]byte(raw), &index) != nil {
		t.Fatalf("invalid resident summary (%d bytes): %q", len(raw), raw)
	}
	if len(index.Touched) != 0 || len(index.OtherOpen) == 0 || len(index.OtherOpen) > 15 {
		t.Fatalf("expected bounded open-topic summaries: %+v", index)
	}
	return raw, index
}

func routerIndexTopic(t *testing.T, index boardIndexSnapshot, name string) boardIndexTopicSummary {
	t.Helper()
	for _, topic := range index.OtherOpen {
		if topic.Topic == name {
			return topic
		}
	}
	t.Fatalf("missing topic %q: %+v", name, index)
	return boardIndexTopicSummary{}
}

func TestWhiteboardRouterIndexLifecycle(t *testing.T) {
	stores, root := newResidencyStores(t)
	target := nudgeTarget{"router-index-lifecycle", root}
	reply := wsmailbox.ReplyID(target.key)
	if got := stores.RouterBoardIndex(reply); got != "" || len(stores.slots) != 0 {
		t.Fatalf("startup published or admitted a missing board: %q", got)
	}
	if got := (*WhiteboardStores)(nil).RouterBoardIndex(reply); got != "" {
		t.Fatal("nil provider published metadata")
	}
	if stores.RouterBoardIndex("") != "" {
		t.Fatal("empty identity published metadata")
	}
	if _, err := os.Stat(stores.boardDirForKey(target.key)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing-board lookup touched disk: %v", err)
	}
	// A callback may create a board after admission found none (clone/import).
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		var err error
		slot.board, err = wswhiteboard.CreateBoardDB(stores.boardDirForKey(target.key), &wswhiteboard.State{}, stores.options)
		return err
	})
	if stores.RouterBoardIndex(reply) != "" {
		t.Fatal("empty resident board published an index")
	}
	residencySeed(t, stores, target, residencyAskTopic)
	initial, index := routerIndexSnapshot(t, stores, target.key)
	topic := routerIndexTopic(t, index, "Work")
	if topic.State != "discussing" || !slices.Equal(topic.OpenItemIDs, []int{1}) || len(topic.HeldItemIDs) != 0 {
		t.Fatalf("created board summary: %+v", topic)
	}
	// Dashboard admissions carry no owner key and do not advance Revision.
	reg := wsdashboard.Registration{ReplyID: reply, Project: root}
	revision := stores.Revision(root, target.key)
	if ids, present, err := residencySource(stores).SetBoardHold(reg, 1, true); err != nil || !present || !slices.Equal(ids, []int{1}) {
		t.Fatalf("dashboard hold: ids=%v present=%v err=%v", ids, present, err)
	}
	held, index := routerIndexSnapshot(t, stores, target.key)
	if held == initial || stores.Revision(root, target.key) != revision || !slices.Equal(routerIndexTopic(t, index, "Work").HeldItemIDs, []int{1}) {
		t.Fatalf("hold failed to refresh independently of board revision: %s", held)
	}
	if _, present, err := residencySource(stores).SetBoardHold(reg, 1, false); err != nil || !present {
		t.Fatalf("dashboard release: present=%v err=%v", present, err)
	}
	released, _ := routerIndexSnapshot(t, stores, target.key)
	if released != initial {
		t.Fatalf("hold release lost original metadata: %s", released)
	}
	residencySeed(t, stores, target, "<wb:topic name=\"Work\"><wb:state value=\"researching\" owner=\"lead\" eta_minutes=\"5\"/></wb:topic>")
	mutated, index := routerIndexSnapshot(t, stores, target.key)
	if mutated == initial || routerIndexTopic(t, index, "Work").State != "researching" {
		t.Fatalf("mutation did not refresh summary: %s", mutated)
	}
	// Decoding and editing a returned snapshot cannot alter the publication.
	index.OtherOpen[0].Title = "caller corruption"
	if got := stores.RouterBoardIndex(reply); got != mutated || initial == got {
		t.Fatal("returned metadata aliases the publication or old snapshot changed")
	}
	residencyExpire(t, stores, target)
	if stores.RouterBoardIndex(reply) != "" {
		t.Fatal("evicted board retained classifier metadata")
	}
	residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
		if slot.board.FullHistoryLoaded() {
			return errors.New("metadata reopen loaded full history")
		}
		return nil
	})
	reopened, _ := routerIndexSnapshot(t, stores, target.key)
	if reopened != mutated {
		t.Fatalf("cold reopen lost metadata: %s", reopened)
	}
	if err := stores.Close(); err != nil {
		t.Fatal(err)
	}
	if stores.RouterBoardIndex(reply) != "" {
		t.Fatal("closed stores retained classifier metadata")
	}
}

func TestWhiteboardRouterIndexStampOnlyTransitions(t *testing.T) {
	stores, root := newResidencyStores(t)
	target := nudgeTarget{"router-index-stamps", root}
	residencySeed(t, stores, target, residencyAskTopic)
	initial, _ := routerIndexSnapshot(t, stores, target.key)
	revision, hygiene := stores.Revision(root, target.key), stores.HygieneRevision(root, target.key)
	stamp := func(on bool) {
		t.Helper()
		residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
			failures, err := slot.board.ApplyStagedActions(wsinbox.StagedDelivery{
				EntryID: "stamp-only", Quote: "PRIVATE-STANDING-QUOTE",
				Actions: []wsinbox.StagedAction{{Kind: wsinbox.ActionTopicRubberStamp, Topic: "Work", On: &on, Incarnation: slot.board.State().LoadedAt}},
			})
			if len(failures) != 0 {
				return fmt.Errorf("staged stamp refused: %+v", failures)
			}
			return err
		})
	}
	want := func(on bool) string {
		t.Helper()
		raw, index := routerIndexSnapshot(t, stores, target.key)
		if routerIndexTopic(t, index, "Work").RubberStamp != on ||
			stores.Revision(root, target.key) != revision || stores.HygieneRevision(root, target.key) != hygiene {
			t.Fatalf("stamp-only publication changed revisions or retained stale marker: %s", raw)
		}
		if strings.Contains(raw, "PRIVATE-STANDING-QUOTE") {
			t.Fatal("standing quote entered classifier metadata")
		}
		return raw
	}
	stamp(true)
	if want(true) == initial {
		t.Fatal("stamp ON did not refresh summary")
	}
	for _, masked := range []bool{true, false} {
		residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
			slot.board.MaskRubberStamps(masked)
			return nil
		})
		want(!masked)
	}
	stamp(false)
	if want(false) != initial {
		t.Fatal("stamp OFF did not restore original summary")
	}
}

func TestWhiteboardRouterIndexReplacementAndInvalidation(t *testing.T) {
	for _, action := range []string{"replace", "remove-held", "remove-cold", "sweep"} {
		t.Run(action, func(t *testing.T) {
			stores, root := newResidencyStores(t)
			target := nudgeTarget{"router-index-replace", root}
			residencySeed(t, stores, target, residencyAskTopic)
			initial, _ := routerIndexSnapshot(t, stores, target.key)
			dir := stores.boardDirForKey(target.key)
			if action == "replace" {
				residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
					before := slot.routerIndex.Load()
					if err := slot.board.Close(); err != nil {
						return err
					}
					replacement, err := wswhiteboard.OpenBoardDB(dir, nil, stores.options)
					if err != nil {
						return err
					}
					slot.board = replacement
					if before == nil || before.instance == replacement.Instance() || before.revision != replacement.Revision() {
						return errors.New("replacement did not preserve revision with a new instance")
					}
					return nil
				})
				raw, _ := routerIndexSnapshot(t, stores, target.key)
				stores.mu.Lock()
				slot := stores.slots[dir]
				stores.mu.Unlock()
				if raw != initial || slot.routerIndex.Load().instance != slot.board.Instance() {
					t.Fatal("replacement reused a stale publication")
				}
				return
			}
			if action != "remove-held" {
				residencyExpire(t, stores, target)
			}
			if action == "sweep" {
				ran, err := stores.trySweepDir(dir, func() error { return os.RemoveAll(dir) })
				if err != nil || !ran {
					t.Fatalf("sweep: ran=%v err=%v", ran, err)
				}
			} else if err := stores.evictAndRemoveDir(dir); err != nil {
				t.Fatal(err)
			}
			if stores.RouterBoardIndex(wsmailbox.ReplyID(target.key)) != "" {
				t.Fatal("invalidated board retained metadata")
			}
			residencySeed(t, stores, target, "<wb:topic name=\"Fresh\"><wb:log>new incarnation</wb:log></wb:topic>")
			_, index := routerIndexSnapshot(t, stores, target.key)
			if len(index.OtherOpen) != 1 || index.OtherOpen[0].Topic != "Fresh" {
				t.Fatalf("recreated board retained old topics: %+v", index)
			}
		})
	}
}

func TestWhiteboardRouterIndexColdDoesNotReplay(t *testing.T) {
	f := newParallelStagedStore(t, "alpha")
	f.accepted(t, "approve topic", f.stamp("alpha", true))
	residencyExpire(t, f.boards, nudgeTarget{f.key, f.root})
	var observations atomic.Int32
	f.boards.options.Observe = func(string) { observations.Add(1) }
	before := f.boards.recoverySnapshot(f.root, f.key)
	for range 3 {
		if raw := f.boards.RouterBoardIndex(f.reply); raw != "" {
			t.Fatalf("cold classifier lookup published metadata: %s", raw)
		}
	}
	if observations.Load() != 0 || f.pages.Load() != 0 || f.nudges.Load() != 0 || f.boards.holdsDir(f.boards.boardDirForKey(f.key)) {
		t.Fatal("cold classifier lookup opened SQLite or replayed accepted actions")
	}
	if after := f.boards.recoverySnapshot(f.root, f.key); after != before {
		t.Fatalf("cold lookup changed recovery state: %+v -> %+v", before, after)
	}
	// The explicit reader, in contrast, must open and replay before publishing.
	f.withBoard(t, func(board *wswhiteboard.BoardDB) {
		if _, ok := board.RubberStampQuotes()["alpha"]; !ok {
			t.Fatal("explicit reopen failed to replay pending approval")
		}
	})
	_, index := routerIndexSnapshot(t, f.boards, f.key)
	if !routerIndexTopic(t, index, "alpha").RubberStamp || f.pages.Load() != 1 || observations.Load() == 0 {
		t.Fatal("explicit reopen did not publish replayed approval")
	}
}

func TestWhiteboardRouterIndexBoundedScrubbedMetadata(t *testing.T) {
	for _, wide := range []bool{false, true} {
		t.Run(fmt.Sprintf("wide=%v", wide), func(t *testing.T) {
			stores, root := newResidencyStores(t)
			target := nudgeTarget{"router-index-private-owner-key", root}
			state := wswhiteboard.State{Counter: 20, EntrySeq: 40, PanelCounter: 20, Labels: map[string]string{}, LoadedAt: "2026-12-01T00:00:00Z"}
			for i := range 20 {
				key := fmt.Sprintf("topic-%02d", i)
				title := key + " " + target.key + " Bearer private-credential"
				if wide {
					title += strings.Repeat("長<&\"", 300)
				}
				state.Labels[key] = title
				state.Topics = append(state.Topics, wswhiteboard.TopicDoc{Name: key, Entries: []wswhiteboard.Entry{
					{ID: fmt.Sprintf("e%d", i*2+1), Kind: wswhiteboard.EntryPanel, PanelID: fmt.Sprintf("p%d", i+1), PanelName: "PRIVATE-PANEL-NAME", Text: "PRIVATE-PANEL-BODY"},
					{ID: fmt.Sprintf("e%d", i*2+2), Kind: wswhiteboard.EntryAgent, Text: "PRIVATE-LOG-BODY"},
				}})
				state.Items = append(state.Items, wswhiteboard.Item{ID: i + 1, Topic: key, Class: wswhiteboard.ClassCheck, Title: "PRIVATE-ITEM-TITLE", Status: wswhiteboard.StatusOpen})
			}
			env := wswhiteboard.Env{Now: nudgeNow, RelatableAgent: func(string) bool { return true }}
			if _, problems := wswhiteboard.Apply(&state, `<wb:topic name="topic-00"><wb:relate agent="id:private-agent" role="PRIVATE-AGENT-ROLE"/></wb:topic>`, env); len(problems) != 0 {
				t.Fatal(problems)
			}
			residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
				var err error
				slot.board, err = wswhiteboard.CreateBoardDB(stores.boardDirForKey(target.key), &state, stores.options)
				return err
			})
			raw, index := routerIndexSnapshot(t, stores, target.key)
			if len(index.OtherOpen) != 15 || index.OmittedTopics != 5 {
				t.Fatalf("topic limit lost omissions: %+v", index)
			}
			for _, secret := range []string{target.key, "private-credential", "PRIVATE-PANEL-NAME", "PRIVATE-PANEL-BODY", "PRIVATE-LOG-BODY", "PRIVATE-ITEM-TITLE", "private-agent", "PRIVATE-AGENT-ROLE"} {
				if strings.Contains(raw, secret) {
					t.Fatalf("non-summary or secret text %q leaked", secret)
				}
			}
			if !wide && len(index.OtherOpen[0].OpenItemIDs) != 1 {
				t.Fatal("small summary dropped open item identity")
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &wire); err != nil {
				t.Fatal(err)
			}
			var topics []map[string]json.RawMessage
			if err := json.Unmarshal(wire["other_open"], &topics); err != nil {
				t.Fatal(err)
			}
			for _, topic := range topics {
				for key := range topic {
					if !slices.Contains([]string{"topic", "title", "state", "rubber_stamp", "open_item_ids", "held_item_ids", "omitted_open_items"}, key) {
						t.Fatalf("non-summary field %q entered classifier", key)
					}
				}
			}
			// A consumer mutation must not reach either shared JSON or BoardDB.
			index.OtherOpen[0].Title = "consumer edit"
			residencyUse(t, stores, target, func(slot *whiteboardSlot) error {
				idx := slot.board.BoardIndex(nil)
				if len(idx.Topics) != 15 || !strings.Contains(idx.Topics[0].Title, target.key) {
					return errors.New("publisher mutated source board projection")
				}
				if !wide && (len(idx.Topics[0].Panels) == 0 || len(idx.Topics[0].Agents) == 0 || len(idx.Topics[0].OpenItems) != 1 || idx.Topics[0].OpenItems[0].Title != "PRIVATE-ITEM-TITLE") {
					return errors.New("publisher removed source panel, agent or item metadata")
				}
				return nil
			})
			if stores.RouterBoardIndex(wsmailbox.ReplyID(target.key)) != raw {
				t.Fatal("consumer edit corrupted next publication")
			}
		})
	}
}

func TestWhiteboardRouterIndexConcurrentAdmissions(t *testing.T) {
	stores, root := newResidencyStores(t)
	writer := nudgeTarget{"router-index-writer", root}
	peer := nudgeTarget{"router-index-peer", root}
	residencySeed(t, stores, writer, residencyAskTopic)
	residencySeed(t, stores, peer, "<wb:topic name=\"Peer\"><wb:log>independent board</wb:log></wb:topic>")
	before, _ := routerIndexSnapshot(t, stores, writer.key)
	peerBefore, _ := routerIndexSnapshot(t, stores, peer.key)
	entered, release, holderDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	var holderErr error
	go func() {
		defer close(holderDone)
		holderErr = stores.use(root, writer.key, nil, false, func(slot *whiteboardSlot) error {
			return slot.board.Update(func(state *wswhiteboard.State) error {
				if state.Labels == nil {
					state.Labels = map[string]string{}
				}
				state.Labels["Work"] = "Committed new label"
				close(entered)
				<-release
				return nil
			})
		})
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "writer joined", holderDone)
	})
	wstestutil.WaitSignal(t, "writer holds admission and board locks", entered)
	readDone := make(chan struct{})
	var got, other string
	go func() {
		defer close(readDone)
		got = stores.RouterBoardIndex(wsmailbox.ReplyID(writer.key))
		other = stores.RouterBoardIndex(wsmailbox.ReplyID(peer.key))
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "snapshot reader joined", readDone)
	})
	wstestutil.WaitSignal(t, "snapshot read completed while writer still owns both locks", readDone)
	if got != before || other != peerBefore {
		t.Fatal("uncommitted or cross-board metadata reached classifier")
	}
	peerDone := make(chan struct{})
	var peerErr error
	go func() {
		defer close(peerDone)
		peerErr = stores.use(root, peer.key, nil, false, func(slot *whiteboardSlot) error {
			return slot.board.Update(func(state *wswhiteboard.State) error {
				if state.Labels == nil {
					state.Labels = map[string]string{}
				}
				state.Labels["Peer"] = "Peer committed label"
				return nil
			})
		})
	}()
	t.Cleanup(func() {
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "peer admission joined", peerDone)
	})
	wstestutil.WaitSignal(t, "peer admission completed while writer blocked", peerDone)
	if peerErr != nil {
		t.Fatal(peerErr)
	}
	peerAfter, _ := routerIndexSnapshot(t, stores, peer.key)
	if peerAfter == peerBefore || stores.RouterBoardIndex(wsmailbox.ReplyID(writer.key)) != before {
		t.Fatal("peer commit failed or changed writer publication")
	}
	once.Do(func() { close(release) })
	wstestutil.WaitSignal(t, "writer committed and published", holderDone)
	if holderErr != nil {
		t.Fatal(holderErr)
	}
	after, index := routerIndexSnapshot(t, stores, writer.key)
	if after == before || routerIndexTopic(t, index, "Work").Title != "Committed new label" ||
		!slices.Equal(routerIndexTopic(t, index, "Work").OpenItemIDs, []int{1}) {
		t.Fatalf("writer did not publish after commit: %s", after)
	}
}

// Capture the actual ClassifyPageInput request while keeping model work scripted.
type routerIndexDecisionPool struct {
	mu       sync.Mutex
	requests []wsagent.EphemeralRequest
}

func (*routerIndexDecisionPool) SupportsHarness(string) bool { return true }
func (p *routerIndexDecisionPool) Execute(_ context.Context, request wsagent.EphemeralRequest) (string, error) {
	p.mu.Lock()
	p.requests = append(p.requests, request)
	p.mu.Unlock()
	return "{\"route\":\"lead\",\"confidence\":\"high\",\"mixed\":false,\"lead_delivery\":\"follow_up\",\"reason\":\"Owner decision\"}", nil
}

func (p *routerIndexDecisionPool) take(t *testing.T) wsagent.EphemeralRequest {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) != 1 {
		t.Fatalf("classifier requests=%d, want exactly one per input", len(p.requests))
	}
	request := p.requests[0]
	p.requests = nil
	return request
}

func TestWhiteboardRouterIndexKeylessDashboardClassifier(t *testing.T) {
	f := newBoardRouteWithHistory(t, "lead", false)
	pool := &routerIndexDecisionPool{}
	f.host.SetUserRouter(pool, nil)
	classify := func() map[string]json.RawMessage {
		t.Helper()
		f.host.ClassifyPageInput(f.ctx, f.lead, wsinbox.Entry{
			User: true, Operator: true, Parts: []string{"What is on the board?"},
		})
		request := pool.take(t)
		var data map[string]json.RawMessage
		if err := json.Unmarshal([]byte(request.Prompt), &data); err != nil {
			t.Fatal(err)
		}
		if request.Acquire.Mode != wsagent.PureOneShot || len(f.backend.snapshot()) != 0 {
			t.Fatal("classifier started tool-capable worker work")
		}
		if strings.Contains(request.Prompt, f.key) {
			t.Fatal("owner key leaked in classifier prompt")
		}
		return data
	}
	if _, ok := classify()["board_index"]; ok {
		t.Fatal("absent board injected classifier metadata")
	}
	target := nudgeTarget{f.key, f.root}
	residencySeed(t, f.boards, target, residencyAskTopic)
	residencyUse(t, f.boards, target, func(slot *whiteboardSlot) error {
		return slot.board.Update(func(state *wswhiteboard.State) error {
			if state.Labels == nil {
				state.Labels = map[string]string{}
			}
			state.Labels["Work"] = "Review " + f.key
			return nil
		})
	})
	residencyExpire(t, f.boards, target)
	if _, ok := classify()["board_index"]; ok || f.boards.holdsDir(f.boards.boardDirForKey(f.key)) {
		t.Fatal("cold classifier lookup opened or injected the board")
	}
	// A real dashboard hold reopens and publishes with key="".
	reg := wsdashboard.Registration{ReplyID: f.lead, Project: f.root}
	if ids, present, err := residencySource(f.boards).SetBoardHold(reg, 1, true); err != nil || !present || !slices.Equal(ids, []int{1}) {
		t.Fatalf("keyless dashboard update: ids=%v present=%v err=%v", ids, present, err)
	}
	raw, _ := routerIndexSnapshot(t, f.boards, f.key)
	if !strings.Contains(raw, f.key) {
		t.Fatal("fixture did not exercise owner-key consumption scrubbing after keyless publication")
	}
	data := classify()
	var index boardIndexSnapshot
	if err := json.Unmarshal(data["board_index"], &index); err != nil {
		t.Fatal(err)
	}
	topic := routerIndexTopic(t, index, "Work")
	if len(data["board_index"]) > 4096 || len(index.OtherOpen) > 15 ||
		!strings.HasPrefix(topic.Title, "Review ") || !slices.Equal(topic.HeldItemIDs, []int{1}) ||
		strings.Contains(topic.Title, f.key) {
		t.Fatalf("classifier lost bounded, scrubbed live dashboard metadata: %+v", topic)
	}
	if f.boards.RouterBoardIndex(f.lead) != raw {
		t.Fatal("prompt consumption mutated the provider publication")
	}
}
