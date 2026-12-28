package wsagent

import (
	"context"
	"testing"

	"github.com/kang-sw/devenv/internal/wsinbox"
)

func withStagedAction(e wsinbox.Entry) wsinbox.Entry {
	on := true
	e.StagedActions = []wsinbox.StagedAction{{Kind: wsinbox.ActionTopicRubberStamp, Topic: "plan", On: &on}}
	return e
}

func TestStagedActionSkipsClassifier(t *testing.T) {
	question := routerQuestion("Where is the entry point?")
	for _, allowBoard := range []bool{false, true} {
		if _, ok := routerRequest(question, allowBoard); !ok {
			t.Fatalf("allowBoard=%v: the plain question is ineligible", allowBoard)
		}
		if _, ok := routerRequest(withStagedAction(question), allowBoard); ok {
			t.Errorf("allowBoard=%v: a staged action is eligible", allowBoard)
		}
	}
	f := newRouterFixture(t)
	if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, withStagedAction(question)); route != nil {
		t.Fatalf("staged action got route %T", route)
	}
	if n := len(f.pool.requests()); n != 0 {
		t.Fatalf("staged action made %d classifier calls", n)
	}
}

// A route classified for the same text must not admit a record that carries an
// action.
func TestStagedActionRefusedAtAdmission(t *testing.T) {
	f := newRouterFixture(t)
	route, staged := f.classify(t, "explore_new", "Where is the entry point?")
	var plain wsinbox.Record
	if _, _, err := staged.Commit(wsinbox.Dir(t.TempDir()), true, func(r wsinbox.Record) bool {
		plain = r
		return true
	}); err != nil {
		t.Fatal(err)
	}
	acted := plain
	acted.Entry = withStagedAction(plain.Entry)
	if route.Admit(acted) {
		t.Fatal("a staged action was admitted")
	}
	if len(f.runner.RouterHistory(f.c.id).Cards) != 0 || f.backend.startCount() != 0 {
		t.Fatal("a refused action published work")
	}
}

func TestStagedActionGetsNoBoardTarget(t *testing.T) {
	f := newBoardRunner(t)
	u := f.runner.userRouter.Load()
	plain, acted := routerTargets{}, routerTargets{}
	if err := u.boardTargets(f.c, f.lead, boardDecisionInput(), plain); err != nil || len(plain) == 0 {
		t.Fatalf("control input: %d targets, %v", len(plain), err)
	}
	if err := u.boardTargets(f.c, f.lead, withStagedAction(boardDecisionInput()), acted); err != nil || len(acted) != 0 {
		t.Fatalf("staged action: %d targets, %v", len(acted), err)
	}
}
