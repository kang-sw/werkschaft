package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWhiteboardReadJSONMemoPreservesFingerprintBytes(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, "<wb:topic name=\"A\"><wb:log>retained history</wb:log></wb:topic>")
	read := func(mode boardReadMode) *byte {
		t.Helper()
		record := sessionRecord{}
		record.Root = f.root
		var raw bytes.Buffer
		if err := f.s.sessions.readWhiteboardMode(&record, f.key, &raw, nil, false, mode); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(record.Whiteboard)
		if err != nil {
			t.Fatal(err)
		}
		want := fmt.Sprintf("\x00board\x00%d\x00%s", len(data), data)
		if raw.String() != want {
			t.Fatalf("mode %d changed persisted fingerprint bytes", mode)
		}
		var first *byte
		if err := f.s.sessions.boards.use(f.root, f.key, nil, false, func(slot *whiteboardSlot) error {
			first = &slot.rawBoard[0]
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return first
	}
	first := read(boardReadFull)
	if read(boardReadFull) != first {
		t.Fatal("unchanged read remarshaled the board")
	}
	// The raw contract is mode-specific even at one generation.
	read(boardReadMetadata)
	read(boardReadFull)
	f.update(t, "<wb:topic name=\"A\"><wb:log>new history</wb:log></wb:topic>")
	if read(boardReadFull) == first {
		t.Fatal("changed board reused old raw bytes")
	}
}

func TestWhiteboardRegistryReadRetainsRelationIndex(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	host := newFakePiAgents()
	f.s.agents = host
	host.states["child"] = wsagent.State{ID: "child", Parent: &wsagent.ParentRef{Kind: wsagent.ParentLead, ReplyID: f.replyID()}}
	f.update(t, "<wb:topic name=\"work\"><wb:relate agent=\"id:child\"/></wb:topic>")
	stores := f.s.sessions.boards
	dir := stores.boardDirForKey(f.key)
	stores.mu.Lock()
	index := stores.agentRelations[dir]
	stores.mu.Unlock()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := stores.use(f.root, f.key, nil, false, func(*whiteboardSlot) error { return nil }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	stores.mu.Lock()
	// A marker written through the retained alias proves read-only admission
	// kept the same map instead of replacing it with equivalent contents.
	index["fixture-marker"] = true
	same := stores.agentRelations[dir]["fixture-marker"]
	delete(index, "fixture-marker")
	stores.mu.Unlock()
	if !same {
		t.Fatal("read-only admission rebuilt the relation index")
	}
	f.update(t, "<wb:topic name=\"work\"><wb:relate agent=\"id:child\" action=\"remove\"/></wb:topic>")
	if stores.agentRelated(f.root, f.key, "child") {
		t.Fatal("mutation did not refresh the relation index")
	}
}

func TestWhiteboardRegistryBlockedReadDoesNotBlockOtherBoards(t *testing.T) {
	t.Parallel()
	f := newParallelWhiteboardFixture(t)
	f.update(t, "<wb:topic name=\"A\"><wb:log>retained</wb:log></wb:topic>")
	stores := f.s.sessions.boards
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "blocked admission completion", done) })
	go func() {
		defer close(done)
		if err := stores.use(f.root, f.key, nil, false, func(*whiteboardSlot) error {
			close(entered)
			<-release
			return nil
		}); err != nil {
			t.Error(err)
		}
	}()
	wstestutil.WaitSignal(t, "first board admission", entered)
	otherDone := make(chan struct{})
	go func() {
		defer close(otherDone)
		if err := stores.use(f.root, f.key+"-other", nil, false, func(*whiteboardSlot) error { return nil }); err != nil {
			t.Error(err)
		}
	}()
	wstestutil.WaitSignal(t, "independent board read", otherDone)
	unblock()
}
