package wsfs

import "testing"

func TestFileWriteSessionPerCallAuthority(t *testing.T) {
	calls, releases := 0, 0
	s := &FileWriteSession{Authority: AuthorityFull, PerCallAuthority: func(hold bool) (Authority, func()) {
		calls++
		if hold {
			t.Error("snapshot held admission")
		}
		return AuthorityWorkdirWrite, func() { releases++ }
	}}
	if s.AuthorityForCall() != AuthorityWorkdirWrite || calls != 1 || releases != 1 {
		t.Fatal("per-call snapshot not resolved and released")
	}
	s.CurrentAuthority = func() Authority { return AuthorityReadOnly }
	if s.AuthorityForCall() != "" || calls != 1 {
		t.Fatal("per-call hook changed CurrentAuthority semantics")
	}
	s.LiveAuthority = true
	if s.AuthorityForCall() != AuthorityReadOnly || calls != 1 {
		t.Fatal("per-call hook overrode live authority")
	}
	s.CurrentAuthority, s.PerCallAuthority = nil, nil
	if s.AuthorityForCall() != AuthorityFull {
		t.Fatal("launch authority fallback changed")
	}
}
