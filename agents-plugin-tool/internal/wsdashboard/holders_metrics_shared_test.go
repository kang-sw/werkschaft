package wsdashboard

import (
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsproctree"
)

func TestHolderTraceSharedInfrastructure(t *testing.T) {
	table := &fakeProcTable{procs: []wsproctree.Proc{
		{PID: 100, Name: "core", RSS: 1000},
		{PID: 101, PPID: 100, Name: "anchor", RSS: 100},
		{PID: 102, PPID: 100, Name: "sibling pipe", RSS: 20},
		{PID: 103, PPID: 102, Name: "sibling child", RSS: 30},
		{PID: 200, Name: "pty", RSS: 2000},
	}}
	clock := &fakeClock{t: time.Unix(1700000000, 0)}
	trace := &holderTrace{snap: table.snap, now: clock.now}
	list := []wsholder.Info{
		{ID: "gc-lock", PID: 100, Child: &wsholder.ChildStatus{PID: 100}},
		{ID: "gc-pipe", PID: 102, Child: &wsholder.ChildStatus{PID: 102}},
		{ID: "gp-shared", PID: 200, Child: &wsholder.ChildStatus{PID: 200}},
	}
	ans := trace.sample(list, 100, 200)
	if len(ans.Holders) != 1 || ans.Holders["gc-pipe"].RSS != 50 {
		t.Fatalf("%+v", ans.Holders)
	}
	if !reflect.DeepEqual(table.asks, [][]int{{102, 102}}) {
		t.Fatalf("roots=%v", table.asks)
	}
	if trace.cachedRSS("gc-lock") != 0 || trace.cachedRSS("gp-shared") != 0 || trace.cachedRSS("gc-pipe") != 50 {
		t.Fatal("wrong cached RSS")
	}
	table.advance(101, time.Second)
	table.advance(102, time.Second)
	clock.t = clock.t.Add(2 * time.Second)
	ans = trace.sample(list, 100, 200)
	if ans.Holders["gc-pipe"].CPU != 50 {
		t.Fatalf("sibling CPU=%v", ans.Holders["gc-pipe"].CPU)
	}
	if list[0].PID != 100 {
		t.Fatal("display/spawn PID changed")
	}
}

func TestHolderTraceSharedInfrastructureInvalidatesCachedRow(t *testing.T) {
	trace, table, _, list := traceFixture()
	before := trace.sample(list)
	if got := before.Holders["hlive"].RSS; got == 0 {
		t.Fatal("missing seed")
	}
	asks := len(table.asks)
	// A fresh in-memory census must remove a previously cached attribution
	// even inside the snapshot reuse window, without an additional OS query.
	ans := trace.sample(list, 4300)
	if _, ok := ans.Holders["hlive"]; ok {
		t.Fatal("shared row remained cached")
	}
	if before.Holders["hlive"].RSS == 0 {
		t.Fatal("previous answer mutated")
	}
	if trace.cachedRSS("hlive") != 0 || len(table.asks) != asks {
		t.Fatal("cachedRSS or snapshot reuse")
	}
}
