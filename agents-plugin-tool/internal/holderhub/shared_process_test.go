package holderhub

import (
	"reflect"
	"sort"
	"testing"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

func TestSharedProcessPIDsUsesGenerationCensus(t *testing.T) {
	h := &Hub{generations: map[string]*generation{
		"core":      {record: core.Record{Kind: "core", PID: 100}},
		"pty":       {record: core.Record{Kind: "pty", PID: 200}},
		"duplicate": {record: core.Record{PID: 100}},
		"unknown":   {record: core.Record{}},
	}}
	got := h.SharedProcessPIDs()
	sort.Ints(got)
	if !reflect.DeepEqual(got, []int{100, 200}) {
		t.Fatalf("%v", got)
	}
	delete(h.generations, "core")
	delete(h.generations, "duplicate")
	got = h.SharedProcessPIDs()
	if !reflect.DeepEqual(got, []int{200}) {
		t.Fatalf("retired census: %v", got)
	}
}
