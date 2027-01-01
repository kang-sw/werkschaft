package mcp

import (
	"context"
	"fmt"
	"regexp"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func closeDeclarationsSmokeSnapshot() declaredConfig {
	return declaredConfig{
		keys: map[string]declaredConfigKey{
			"smoke.value": {Key: "smoke.value", patternRE: regexp.MustCompile("^(?:value)$")},
		},
		rejected: []string{"rejected fixture manifest"},
	}
}

func TestCloseDeclarationsSmokeLifecycle(t *testing.T) {
	for _, skeletal := range []bool{false, true} {
		for _, drainFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("skeletal=%t/drain=%t", skeletal, drainFirst), func(t *testing.T) {
				s := &Server{}
				if !skeletal {
					s = NewServerWithOptions(ServerOptions{
						Root: wstestutil.CanonicalTempDir(t), Env: []string{}, Version: "test",
					})
					if s.inflightDone == nil {
						t.Fatal("constructor did not initialize request accounting")
					}
				}
				s.declared = closeDeclarationsSmokeSnapshot()
				t.Cleanup(s.Close)
				if drainFirst && !s.Drain(context.Background()) {
					t.Fatal("idle Drain did not finish")
				}

				s.Close()
				s.Close()
				if s.declared.keys != nil || s.declared.rejected != nil {
					t.Fatalf("Close retained declarations: %+v", s.declared)
				}
				if finish, ok := s.requestStarted(); ok {
					finish()
					t.Fatal("Close left request admission open")
				}
			})
		}
	}
}

func TestCloseDeclarationsSmokeTrackedReader(t *testing.T) {
	// Keep inflightDone nil to exercise a skeletal server with admitted work.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Server{drainCtx: ctx, drainCancel: cancel, declared: closeDeclarationsSmokeSnapshot()}
	finish, ok := s.requestStarted()
	if !ok {
		t.Fatal("fixture request was refused")
	}
	var finishOnce sync.Once
	release := func() { finishOnce.Do(finish) }
	closed := []chan struct{}{make(chan struct{}), make(chan struct{})}
	t.Cleanup(func() {
		release()
		for _, done := range closed {
			wstestutil.WaitSignal(t, "concurrent Close completed", done)
		}
	})
	for _, done := range closed {
		go func() {
			s.Close()
			close(done)
		}()
	}

	// This test owns the admitted reader. Observe existing cleanup state as
	// the causal barrier: cleanup must progress while that reader is active.
	wstestutil.Wait(t, "Close cleaned up the dashboard before reader release", func() (bool, string) {
		s.dashboard.mu.Lock()
		defer s.dashboard.mu.Unlock()
		return s.dashboard.nudgesClosed, "dashboard nudge admission still open"
	})
	s.inflightMu.Lock()
	draining := s.draining
	key, hasKey := s.declared.keys["smoke.value"]
	hasRejected := len(s.declared.rejected) == 1
	s.inflightMu.Unlock()
	if !draining {
		t.Fatal("Close cleaned up resources before stopping request admission")
	}
	if !hasKey || !key.patternRE.MatchString("value") || !hasRejected {
		t.Fatal("Close changed the active reader's declaration snapshot")
	}
	if ctx.Err() != nil {
		t.Fatalf("Close cancelled active requests: %v", ctx.Err())
	}
	if refused, admitted := s.requestStarted(); admitted {
		refused()
		t.Fatal("Close admitted another reader")
	}
	for _, done := range closed {
		// Cleanup has reached the barrier while this reader still owns its
		// admission, so Close cannot have completed its final release.
		select {
		case <-done:
			t.Fatal("Close returned before the admitted reader finished")
		default:
		}
	}

	release()
	for _, done := range closed {
		wstestutil.WaitSignal(t, "Close released declarations after reader finish", done)
	}
	if s.declared.keys != nil || s.declared.rejected != nil {
		t.Fatalf("quiesced Close retained declarations: %+v", s.declared)
	}
	s.Close()
}
