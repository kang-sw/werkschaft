package wswhiteboard

import (
	"strings"
	"testing"
)

func TestUnheldAckCounts(t *testing.T) {
	s := &State{Items: []Item{
		{ID: 1, Class: ClassPolicy, Status: StatusOpen},
		{ID: 2, Class: ClassTechnical, Status: StatusOpen},
		{ID: 3, Class: ClassAnnounced, Status: StatusOpen},
		{ID: 4, Class: ClassTechnical, Status: StatusAnswered},
	}}
	if s.OpenAskCount() != 1 || s.OpenAckCountExcluding([]int{2}) != 1 || s.OpenAckIDsExcluding([]int{2}) != "3" {
		t.Fatal("state count or IDs")
	}
	v := BuildView(s, ViewInput{Held: []int{2}})
	if len(v.Topics) != 1 || v.Topics[0].UnheldAckCount() != 1 {
		t.Fatalf("view: %+v", v)
	}

	a, err := loadAssets()
	if err != nil {
		t.Fatal(err)
	}
	p := pageDataBase(v, a)
	if p.CountAcks != 1 || p.CountBulk != 1 || p.CountPolicy != 1 {
		t.Fatalf("page counts: %+v", p)
	}
	html := markup(render(t, v))
	wantAll(t, html, `class="chip ok" data-tbar-ask="ack" data-status-count="1"`)
	v = BuildView(s, ViewInput{Held: []int{2, 3}})
	html = markup(render(t, v))
	at := strings.Index(html, `class="chip ok"`)
	if at < 0 || !strings.Contains(strings.SplitN(html[at:], "</button>", 2)[0], " hidden") {
		t.Fatal("held ack chip must remain hidden and available for resume")
	}
}

func TestOpenAckIDsExcluding(t *testing.T) {
	var nilState *State
	if got := nilState.OpenAckIDsExcluding([]int{1}); got != "" {
		t.Fatalf("nil State.OpenAckIDsExcluding = %q, want empty", got)
	}
	if got := (&State{}).OpenAckIDsExcluding([]int{1}); got != "" {
		t.Fatalf("empty State.OpenAckIDsExcluding = %q, want empty", got)
	}

	s := &State{Items: []Item{
		{ID: 12, Class: ClassTechnical, Status: StatusOpen},
		{ID: 5, Class: ClassPolicy, Status: StatusOpen},
		{ID: 9, Class: ClassAnnounced, Status: StatusAnswered},
		{ID: 3, Class: ClassAnnounced, Status: StatusOpen},
		{ID: 7, Class: ClassTechnical, Status: StatusOpen},
		{ID: 1, Class: ClassCheck, Status: StatusOpen},
	}}

	if got := s.OpenAckIDsExcluding(nil); got != "3 7 12" {
		t.Fatalf("OpenAckIDsExcluding(nil) = %q, want %q", got, "3 7 12")
	}
	if got := s.OpenAckIDsExcluding([]int{5, 9, 7, 7, 99}); got != "3 12" {
		t.Fatalf("OpenAckIDsExcluding(mixed held) = %q, want %q", got, "3 12")
	}
	if got := s.OpenAckIDsExcluding([]int{3, 7, 12}); got != "" {
		t.Fatalf("OpenAckIDsExcluding(all open acks held) = %q, want empty", got)
	}
}
