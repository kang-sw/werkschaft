package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wslockview"
)

type remoteFenceRouteService struct {
	wakeLockService
	fenceErr    error
	commitErr   error
	remoteCalls [][3]string
	legacyCalls []string
}

func (s *remoteFenceRouteService) RemoteFence(_ context.Context, profile, lane, domain string) error {
	return s.fenceErr
}

func (s *remoteFenceRouteService) CommitRemoteLockFence(profile, lane, domain string) (*execjob.LockFinish, error) {
	s.remoteCalls = append(s.remoteCalls, [3]string{profile, lane, domain})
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
}
