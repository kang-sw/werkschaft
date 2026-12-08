package wslockremote

import (
	"github.com/google/uuid"
	"testing"
)

func TestHoldValidateStart(t *testing.T) {
	base := func() Control {
		return Control{Type: ControlStart, Mode: ModeHold, Domain: uuid.NewString(), Project: "project", WorktreeKey: "worktree", RemoteRoot: t.TempDir()}
	}
	s := base()
	if err := ValidateStart(&s); err != nil {
		t.Fatal("hold without remote payload", err)
	}
	for name, change := range map[string]func(*Control){
		"sync":          func(s *Control) { s.Sync = []string{"src"} },
		"fetch":         func(s *Control) { s.Fetch = []string{"out"} },
		"sync_mode":     func(s *Control) { s.SyncMode = SyncModeIncremental },
		"job_breakaway": func(s *Control) { s.JobBreakaway = true },
		"unknown_mode":  func(s *Control) { s.Mode = "unknown" },
	} {
		t.Run(name, func(t *testing.T) {
			s := base()
			change(&s)
			if err := ValidateStart(&s); err == nil {
				t.Fatal("invalid hold accepted")
			}
		})
	}
}
