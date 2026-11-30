package wsagent

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func initTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	if out, err := exec.Command("git", "init", "-q", "-b", "main", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", dir, err, out)
	}
}

func TestAmbientSteerWithParallelWorktreeDirective(t *testing.T) {
	wsstate.ClearParallelWorktreeModeCache()
	repo := t.TempDir()
	initTestGitRepo(t, repo)
	cache := t.TempDir()

	mgr := wsstate.NewManager(wsstate.Options{CacheHome: cache})
	if err := mgr.SetParallelWorktreeMode(repo, true); err != nil {
		t.Fatalf("SetParallelWorktreeMode(true): %v", err)
	}

	r := &Runner{opts: Options{Keys: &ambientKeyStore{value: "Korean"}, Config: wsconfig.Options{CacheHome: cache}}, convs: map[string]*conv{}}
	c := &conv{r: r, rec: Record{Lead: true, WSKey: "lead-key", Root: repo, ReplyID: "lead"}}
	c.refreshAmbient()

	if !c.parallelWorktree {
		t.Fatal("c.parallelWorktree = false after refreshAmbient, want true")
	}
	if !strings.Contains(c.ambient, ParallelWorktreeDirective) || !strings.Contains(c.ambient, "Korean") {
		t.Fatalf("c.ambient missing combined directives: %q", c.ambient)
	}
	if got := c.steerWithDirective("steer message", []wsinbox.Record{{}}); !strings.Contains(got, ParallelWorktreeDirective) || strings.Count(got, "<"+ambientBlockName+">") != 1 {
		t.Fatalf("steerWithDirective ON = %q", got)
	}
	if got := c.steerWithDirective("steer message", []wsinbox.Record{{Entry: wsinbox.Entry{WhiteboardFirst: true}}}); !strings.Contains(got, ParallelWorktreeDirective) || !strings.Contains(got, whiteboardFirstDirective) || strings.Count(got, "<"+ambientBlockName+">") != 1 {
		t.Fatalf("steerWithDirective ON+whiteboard = %q", got)
	}

	// Toggle OFF -> refreshAmbient removes it immediately.
	if err := mgr.SetParallelWorktreeMode(repo, false); err != nil {
		t.Fatalf("SetParallelWorktreeMode(false): %v", err)
	}
	c.refreshAmbient()
	if c.parallelWorktree {
		t.Fatal("c.parallelWorktree = true after disable + refreshAmbient, want false")
	}
	if strings.Contains(c.ambient, ParallelWorktreeDirective) {
		t.Fatalf("c.ambient retained directive after disable: %q", c.ambient)
	}
	if got := c.steerWithDirective("steer message", []wsinbox.Record{{}}); got != "steer message" {
		t.Fatalf("steerWithDirective OFF = %q, want unchanged text", got)
	}
}

func TestHostedLeadAmbientParallelWorktreeLiveToggle(t *testing.T) {
	wsstate.ClearParallelWorktreeModeCache()
	h := newLeadHarness(t)
	initTestGitRepo(t, h.root)
	mgr := wsstate.NewManager(wsstate.Options{CacheHome: h.opts.Config.CacheHome})
	if err := mgr.SetParallelWorktreeMode(h.root, true); err != nil {
		t.Fatalf("SetParallelWorktreeMode(true): %v", err)
	}
	h.start()

	id := h.lead(BackendClaude, LeadOptions{}).ID
	h.send(id, "first turn")
	holder := h.holder(id)
	wantFirst := h.envelope("first turn") + "\n\n" + ambientBlock(ParallelWorktreeDirective)
	eventually(t, "first turn carries parallel directive", func() bool {
		return slices.Equal(h.userInputs(holder), []string{wantFirst})
	})
	h.holders.out(holder, turnLines("sess-1", "u1", "ok")...)
	h.idle(id)

	// Toggle OFF while hosted lead is open -> RefreshAmbient -> next turn drops it.
	if err := mgr.SetParallelWorktreeMode(h.root, false); err != nil {
		t.Fatalf("SetParallelWorktreeMode(false): %v", err)
	}
	h.runner.RefreshAmbient()
	h.send(id, "second turn")
	wantSecond := h.envelope("second turn")
	eventually(t, "second turn removes parallel directive", func() bool {
		return slices.Equal(h.userInputs(holder), []string{wantFirst, wantSecond})
	})
}
