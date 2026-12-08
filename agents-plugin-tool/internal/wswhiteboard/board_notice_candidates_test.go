package wswhiteboard

import (
	"reflect"
	"testing"
	"time"
)

func TestBoardNotifyCandidatesSkipFullHistory(t *testing.T) {
	for _, state := range []string{"researching", "awaiting-confirmation", "absent", "closed"} {
		t.Run(state, func(t *testing.T) {
			s := &State{}
			value, attrs := state, ""
			if state == "researching" {
				attrs = ` owner="researcher" eta_minutes="1"`
			}
			if state == "closed" {
				value = StateWaiting
			}
			command := `<wb:topic name="Work"><wb:log>history</wb:log>`
			if state != "absent" {
				command += `<wb:state value="` + value + `"` + attrs + `/>`
			}
			if state == "closed" {
				command += `<wb:close/>`
			}
			stateApply(t, s, command+`</wb:topic>`, stateNow)
			dir := createDisplayDB(t, *s)
			var observer displayObserver
			b := openTestBoardDB(t, dir, nil, observer.options())
			next, due, err := b.PeekNotify("lead", stateNow.Add(2*time.Hour))
			if err != nil || due || !next.IsZero() {
				t.Fatalf("peek: next=%v due=%v err=%v", next, due, err)
			}
			if _, err := b.Notify("lead", stateNow.Add(2*time.Hour), func() bool { t.Fatal("ineligible topic reached gate"); return true }, func(string) error { return nil }, func() {}); err != nil {
				t.Fatal(err)
			}
			if b.full || observer.count("entries-full-load") != 0 || observer.readRows() != 0 {
				t.Fatal("ineligible board loaded retained history")
			}
		})
	}
}

func TestBoardNotifyTicketStemsUseExactWaitingDeclarations(t *testing.T) {
	s := &State{}
	stateApply(t, s, `<wb:topic name="A"><wb:log>history</wb:log><wb:state value="waiting" on="ticket:261208-feat-first ticket:261208-feat-shared"/></wb:topic><wb:topic name="B"><wb:log>history</wb:log><wb:state value="waiting" on="ticket:261208-feat-shared owner"/></wb:topic><wb:topic name="Closed"><wb:log>history</wb:log><wb:state value="waiting" on="ticket:261208-feat-closed"/><wb:close/></wb:topic><wb:topic name="Changed"><wb:log>history</wb:log><wb:state value="waiting" on="ticket:261208-feat-cleared"/><wb:state value="implementing" owner="worker" eta_minutes="2"/></wb:topic>`, stateNow)
	dir := createDisplayDB(t, *s)
	var observer displayObserver
	b := openTestBoardDB(t, dir, nil, observer.options())
	got, err := b.NotifyTicketStems()
	want := []string{"261208-feat-first", "261208-feat-shared"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("stems=%v err=%v, want %v", got, err, want)
	}
	if b.full || observer.count("entries-full-load") != 0 || observer.readRows() != 0 {
		t.Fatal("ticket stem lookup loaded retained history")
	}
	got[0] = "changed detached result"
	again, err := b.NotifyTicketStems()
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Fatal("caller changed notification authority")
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.NotifyTicketStems(); err == nil {
		t.Fatal("closed board accepted ticket lookup")
	}
}
