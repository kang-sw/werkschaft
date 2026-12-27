//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wslockview"
)

// bindClipV2StudioSessions gives each staged VRM pack its own live Studio
// session. Without a provider /studio/session answers 503, and without a
// binding /studio/context answers 404; the browser run treats both as failures.
// One reply per pack, because a reply may bind to only one pack at a time.
func bindClipV2StudioSessions(t *testing.T, fx companionVrmBrowserFixture) {
	t.Helper()
	f := fx.page
	replies := map[string]string{fx.vrm0ID: "studiovrm0", fx.vrm1ID: "studiovrm1"}
	for _, replyID := range replies {
		register(t, f.dir, replyID, f.project, time.Now())
		f.src.setPage(replyID, PageContent{Seq: 1})
		if err := os.MkdirAll(filepath.Join(f.dir, "sessions", replyID), 0700); err != nil {
			t.Fatal(err)
		}
		writeSnapshot(t, f.dir, replyID, &wslive.Snapshot{SchemaVersion: 1, Adapter: "pi", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	}
	f.d.Index().Refresh()
	for _, replyID := range replies {
		waitFor(t, "Studio session "+replyID+" registration", func() bool { _, ok := f.d.Index().Session(replyID); return ok })
	}
	f.d.SetCompanionStudioSession(func(packID, root string) (CompanionStudioSession, error) {
		replyID, ok := replies[packID]
		if !ok {
			return CompanionStudioSession{}, fmt.Errorf("no Studio session fixture for pack %q", packID)
		}
		return CompanionStudioSession{ReplyID: replyID, SessionKey: "browser-clip-v2-" + packID}, nil
	})
}

func TestCompanionClipV2Browser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	shots := os.Getenv("WS_CLIP_V2_QA_SHOTS")
	if shots != "" && (!filepath.IsAbs(shots) || os.Getenv("WS_VRM0_SAMPLE") == "" || os.Getenv("WS_VRM1_SAMPLE") == "") {
		t.Fatal("WS_CLIP_V2_QA_SHOTS requires an absolute directory and both real VRM fixtures")
	}
	fx := startCompanionVrmBrowserFixture(t, "clip-v2")
	bindClipV2StudioSessions(t, fx)
	// The dashboard shell reads the lock projection on load; without a bound
	// lock service /api/locks answers 503.
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		fx.d.SetLockService(nil)
		if err := projection.Close(); err != nil {
			t.Error(err)
		}
	})
	fx.d.SetLockService(wakeLockService{projection})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-clip-v2.browser.cjs", fx.base, shots, fx.vrm0ID, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Companion clip v2 browser verification: %v", err)
	}
}
