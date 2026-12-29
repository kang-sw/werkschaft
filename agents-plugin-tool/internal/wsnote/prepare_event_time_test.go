package wsnote

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestPrepareEventTimeAndActiveNotesLeadProjection(t *testing.T) {
	root := initGitFixture(t)
	cfg := wsconfig.Options{ConfigHome: t.TempDir()}
	state := wsstate.Options{CacheHome: t.TempDir()}
	paths, err := ReadPaths(root, cfg, state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Write(paths[LayerMachine], []Record{{Key: "machine.fixture", Value: strings.Repeat("pinned ", 1000)}}); err != nil {
		t.Fatal(err)
	}
	for _, layer := range []Layer{LayerWorktree, LayerClone, LayerRepo} {
		var records []Record
		for i := 0; i < 25; i++ {
			records = append(records, Record{Key: fmt.Sprintf("routed.%s.%02d", layer, i), Value: "[machine] routed fixture", Priority: i})
		}
		write := Write
		if layer == LayerRepo {
			write = RepoWrite
		}
		if _, err := write(paths[layer], records); err != nil {
			t.Fatal(err)
		}
	}
	legacy := ComputeIn(root, cfg, state, 20, 30)
	active := ComputeIn(root, cfg, state, 20, 30, true)
	if legacy.HiddenTotal() == 0 || !reflect.DeepEqual(active.Hidden, legacy.Hidden) {
		t.Fatalf("overflow changed: active=%v legacy=%v", active.Hidden, legacy.Hidden)
	}
	if !strings.Contains(active.Text, "machine.fixture") || strings.Contains(active.Text, "routed.") {
		t.Fatalf("wrong machine projection: %s", active.Text)
	}
	if got := ComputeIn(root, cfg, state, 20, 30, false); !reflect.DeepEqual(got, legacy) {
		t.Fatal("explicit legacy projection changed bytes or overflow")
	}
	// Routing a note is not overflow: enough ordinary capacity still reports zero.
	if got := ComputeIn(root, cfg, state, 100, 100, true); got.HiddenTotal() != 0 {
		t.Fatalf("routed notes counted as hidden: %v", got.Hidden)
	}
}

func TestPrepareEventTimeAndActiveNotesWorkerProjection(t *testing.T) {
	root := initGitFixture(t)
	cfg := wsconfig.Options{ConfigHome: t.TempDir()}
	state := wsstate.Options{CacheHome: t.TempDir()}
	cache := NewCache()
	paths, err := cache.PathsFor(root, cfg, state, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Write(paths[LayerMachine], []Record{
		{Key: "machine.exposed", Value: strings.Repeat("machine ", 1000), ExposeToWorkers: true},
		{Key: "machine.private", Value: "private fixture"},
		{Key: "machine.muted", Value: "muted fixture", ExposeToWorkers: true},
	}, cache); err != nil {
		t.Fatal(err)
	}
	if err := SetVisible(paths[LayerMachine], []string{"machine.muted"}, false, cache); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(paths[LayerWorktree], []Record{
		{Key: "routed.one", Value: strings.Repeat("x", 2500), Priority: 2, ExposeToWorkers: true},
		{Key: "routed.two", Value: strings.Repeat("y", 2500), Priority: 1, ExposeToWorkers: true},
	}, cache); err != nil {
		t.Fatal(err)
	}
	legacy, err := WorkerNotesBlock(cache, root, cfg, state)
	if err != nil {
		t.Fatal(err)
	}
	active, err := WorkerNotesBlock(cache, root, cfg, state, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(active, "machine.exposed") {
		t.Fatal("exposed machine note missing")
	}
	for _, absent := range []string{"machine.private", "machine.muted", "routed."} {
		if strings.Contains(active, absent) {
			t.Errorf("active worker retained %s", absent)
		}
	}
	_, oldTail, ok := strings.Cut(legacy, "+")
	_, newTail, newOK := strings.Cut(active, "+")
	if !ok || !newOK || oldTail != newTail {
		t.Fatalf("worker overflow changed: legacy=%q active=%q", oldTail, newTail)
	}
	if got, err := WorkerNotesBlock(cache, root, cfg, state, false); err != nil || got != legacy {
		t.Fatalf("legacy changed: %v", err)
	}
	// The read-time palette owns routed notes; a machine-empty worker adds no block.
	if err := SetVisible(paths[LayerMachine], []string{"machine.exposed"}, false, cache); err != nil {
		t.Fatal(err)
	}
	if err := SetVisible(paths[LayerWorktree], []string{"routed.two"}, false, cache); err != nil {
		t.Fatal(err)
	}
	if got, err := WorkerNotesBlock(cache, root, cfg, state, true); err != nil || got != "" {
		t.Fatalf("empty machine block=(%q,%v)", got, err)
	}
}
