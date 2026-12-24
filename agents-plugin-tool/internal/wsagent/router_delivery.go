package wsagent

import (
	"sync"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
)

var _ wsdashboard.LeadPageRoute = (*leadRoute)(nil)

// leadRoute is a classifier verdict for the Lead itself. The inbox keeps
// ownership of the input: Admit never admits and Start has no work. Only
// the delivery mode travels, and SteerAtCommit applies it against the live
// Lead at commit time.
type leadRoute struct {
	c      *conv
	router *userRouter
	gen    uint64
	// steer is the classifier's high-confidence, unmixed steer verdict for
	// a Lead that was busy when the prompt was built.
	steer bool
	// replacesTurn is the prompt-time steer semantics the verdict assumed.
	replacesTurn bool

	commit sync.Once
	result bool
}

func (*leadRoute) Admit(wsinbox.Record) bool { return false }

func (*leadRoute) Start() {}

// SteerAtCommit runs under PageInput. canSteer is the caller's inbox steer
// capability. A steer survives only while the same router, Lead
// incarnation and enabled toggle remain, the Lead is still busy, and its
// steer has not become turn-replacing since the prompt. Any downgrade is
// recorded once; the answer is fixed by the first call.
func (l *leadRoute) SteerAtCommit(canSteer bool) bool {
	l.commit.Do(func() {
		if !l.steer {
			return
		}
		l.result = canSteer && l.live() && l.stillSteerable()
		if !l.result {
			l.router.skipf(l.c.id, routerStageAdmission, routerSkipSteerDowngraded)
		}
	})
	return l.result
}

func (l *leadRoute) live() bool {
	c, r := l.c, l.c.r
	if r.userRouter.Load() != l.router || c.closedOrParked.Load() || r.resident(c.id) != c {
		return false
	}
	lead, _, live := r.routerLead(c.id)
	return live && lead.OpenGen == l.gen && r.userMessagePreRouterActive(lead)
}

func (l *leadRoute) stillSteerable() bool {
	now := l.c.routerLeadState()
	return now.busy && (l.replacesTurn || !now.replacesTurn)
}
