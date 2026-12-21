package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockhistory"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

type remoteFenceRouteService struct {
	wakeLockService
	fenceErr    error
	commitErr   error
	mismatch    bool
	remoteCalls [][3]string
	legacyCalls []string
}

func (s *remoteFenceRouteService) RemoteFence(_ context.Context, profile, lane, domain string) error {
	return s.fenceErr
}

func (s *remoteFenceRouteService) CommitRemoteLockFence(profile, lane, domain string) (*execjob.LockFinish, error) {
	s.remoteCalls = append(s.remoteCalls, [3]string{profile, lane, domain})
	if s.mismatch {
		return &execjob.LockFinish{Domain: domain, Lane: "other-lane", Profile: "other-profile", ExecID: "exec_other", Outcome: "fenced"}, nil
	}
	if s.commitErr != nil {
		return &execjob.LockFinish{Domain: domain, Lane: lane, Profile: profile, ExecID: "exec_remote_fence", Outcome: "fenced"}, s.commitErr
	}
	return &execjob.LockFinish{Domain: domain, Lane: lane, Profile: profile, ExecID: "exec_remote_fence", Owner: "lead", Outcome: "fenced"}, nil
}

func (s *remoteFenceRouteService) CommitLockFence(domain string) (*execjob.LockFinish, error) {
	s.legacyCalls = append(s.legacyCalls, domain)
	return &execjob.LockFinish{Domain: domain, Lane: "heavy", ExecID: "exec_legacy", Outcome: "fenced"}, nil
}

func TestRemoteLockFenceRouteProofAndPersistence(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fenceErr   error
		commitErr  error
		wantStatus int
		wantCode   string
		wantCommit bool
		wantHist   int
	}{
		{"remote_fence_success", nil, nil, http.StatusNoContent, "", true, 1},
		{"remote_domain_absent", fmt.Errorf("remote worker fence_not_found: %w", wslockremote.ErrFenceNotFound), nil, http.StatusNoContent, "", true, 1},
		{"transport_error_never_proves", errors.New("ssh dial failed"), nil, http.StatusConflict, "fence_failed", false, 0},
		{"persistence_failure_visible", fmt.Errorf("remote worker fence_not_found: %w", wslockremote.ErrFenceNotFound), errors.New("injected put failure"), http.StatusInternalServerError, "fence_persistence_failed", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, p, h, _ := lockHistoryFixture(t)
			var logBuf bytes.Buffer
			d.log = &logBuf
			svc := &remoteFenceRouteService{wakeLockService: wakeLockService{p}, fenceErr: tc.fenceErr, commitErr: tc.commitErr}
			d.SetLockService(svc)
			domain := uuid.NewString()
			w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(domain, "build"), "127.0.0.1:12", "http://127.0.0.1")
			if tc.wantCode != "" {
				assertLockCode(t, w, tc.wantStatus, tc.wantCode)
			} else if w.Code != tc.wantStatus {
				t.Fatalf("response = %d %s", w.Code, w.Body.String())
			}
			if len(svc.legacyCalls) != 0 {
				t.Fatalf("remote fence used domain-only commit: %v", svc.legacyCalls)
			}
			if tc.wantCommit {
				if len(svc.remoteCalls) != 1 || svc.remoteCalls[0] != [3]string{"build", "heavy", domain} {
					t.Fatalf("remote commits = %v", svc.remoteCalls)
				}
			} else if len(svc.remoteCalls) != 0 {
				t.Fatalf("unproven fence committed: %v", svc.remoteCalls)
			}
			if tc.commitErr != nil && (strings.Contains(w.Body.String(), tc.commitErr.Error()) || strings.Contains(logBuf.String(), tc.commitErr.Error())) {
				t.Fatalf("raw commit error leaked: body=%s log=%s", w.Body.String(), logBuf.String())
			}
			entries := h.Snapshot().Entries
			if len(entries) != tc.wantHist {
				t.Fatalf("history entries = %+v, want %d", entries, tc.wantHist)
			}
			if tc.wantHist == 1 && (entries[0].ExecID != "exec_remote_fence" || entries[0].Outcome != "fenced") {
				t.Fatalf("history entry = %+v", entries[0])
			}
		})
	}

	t.Run("local_fence_never_uses_remote_commit", func(t *testing.T) {
		d, p, _, _ := lockHistoryFixture(t)
		svc := &remoteFenceRouteService{wakeLockService: wakeLockService{p}}
		d.SetLockService(svc)
		original := localLockFence
		t.Cleanup(func() { localLockFence = original })
		localLockFence = func(context.Context, *wslockview.Projector, string, string) error { return nil }
		domain := uuid.NewString()
		w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(domain, ""), "127.0.0.1:12", "http://127.0.0.1")
		if w.Code != http.StatusNoContent {
			t.Fatalf("response = %d %s", w.Code, w.Body.String())
		}
		if len(svc.remoteCalls) != 0 {
			t.Fatalf("local fence used remote commit: %v", svc.remoteCalls)
		}
		if len(svc.legacyCalls) != 1 || svc.legacyCalls[0] != domain {
			t.Fatalf("local fence legacy commits = %v", svc.legacyCalls)
		}
	})

	// A failed remote proof commit must not flip preexisting history (or the
	// projector) to fenced via finishLockFence, however the fence proved out.
	t.Run("commit_failure_preserves_preexisting_history", func(t *testing.T) {
		d, p, h, _ := lockHistoryFixture(t)
		var logBuf bytes.Buffer
		d.log = &logBuf
		svc := &remoteFenceRouteService{wakeLockService: wakeLockService{p}, fenceErr: fmt.Errorf("remote worker fence_not_found: %w", wslockremote.ErrFenceNotFound), commitErr: errors.New("injected put failure")}
		d.SetLockService(svc)
		domain := uuid.NewString()
		if _, _, err := h.Record(wslockhistory.Entry{AttemptID: domain, HostID: "build", Lane: "heavy", ExecID: "exec_pre", Owner: "lead", Outcome: "pass"}); err != nil {
			t.Fatal(err)
		}
		w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(domain, "build"), "127.0.0.1:12", "http://127.0.0.1")
		assertLockCode(t, w, http.StatusInternalServerError, "fence_persistence_failed")
		if strings.Contains(w.Body.String(), "injected put failure") || strings.Contains(logBuf.String(), "injected put failure") {
			t.Fatalf("raw commit error leaked: body=%s log=%s", w.Body.String(), logBuf.String())
		}
		entries := h.Snapshot().Entries
		if len(entries) != 1 || entries[0].ExecID != "exec_pre" || entries[0].Outcome != "pass" {
			t.Fatalf("preexisting history attributed on failed commit: %+v", entries)
		}
		if got := p.LockOutcome(domain); got == "fenced" {
			t.Fatalf("projector attributed fenced on failed commit: %q", got)
		}
	})

	// A commit finish bound to another profile/lane must not attribute that
	// history for a not-found fence against the requested triple.
	t.Run("commit_mismatch_preserves_other_profile_history", func(t *testing.T) {
		d, p, h, _ := lockHistoryFixture(t)
		svc := &remoteFenceRouteService{wakeLockService: wakeLockService{p}, fenceErr: fmt.Errorf("remote worker fence_not_found: %w", wslockremote.ErrFenceNotFound), mismatch: true}
		d.SetLockService(svc)
		domain := uuid.NewString()
		if _, _, err := h.Record(wslockhistory.Entry{AttemptID: domain, HostID: "other-profile", Lane: "other-lane", ExecID: "exec_other", Owner: "lead", Outcome: "pass"}); err != nil {
			t.Fatal(err)
		}
		w := lockRequest(d, http.MethodPost, "/api/locks/fence", lockActionJSON(domain, "build"), "127.0.0.1:12", "http://127.0.0.1")
		assertLockCode(t, w, http.StatusInternalServerError, "fence_persistence_failed")
		if strings.Contains(w.Body.String(), "other-profile") {
			t.Fatalf("mismatch detail leaked: body=%s", w.Body.String())
		}
		entries := h.Snapshot().Entries
		if len(entries) != 1 || entries[0].ExecID != "exec_other" || entries[0].Outcome != "pass" || entries[0].HostID != "other-profile" || entries[0].Lane != "other-lane" {
			t.Fatalf("other-profile history attributed on mismatch: %+v", entries)
		}
		if len(svc.remoteCalls) != 1 || svc.remoteCalls[0] != [3]string{"build", "heavy", domain} {
			t.Fatalf("remote commits = %v", svc.remoteCalls)
		}
	})
}
