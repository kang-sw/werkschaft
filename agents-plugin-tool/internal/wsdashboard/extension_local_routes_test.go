package wsdashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestExtensionLocalDevOnDemandLaunchRevalidates(t *testing.T) {
	requirePython3InDashboardTest(t)
	d, base, cookie := startExtensionTestDaemon(t, false, "")
	const id = "local-demand"
	dir, raw := localRegistryFixture(t, id)
	localRegistryWrite(t, filepath.Join(dir, "src", "adapter.py"), []byte(phase3TestAdapterPy))
	localRegistryWrite(t, filepath.Join(dir, "src", "next.py"), []byte(phase3TestAdapterPy))
	raw = bytes.Replace(raw, []byte(`"version":"1.0.0"`), []byte(`"version":"1.0.0","run_mode":"on-demand"`), 1)
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
	localDevRegisterHTTP(t, base, cookie, dir)
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	if snap, _ := d.extSupervisor.Snapshot(id); snap.Running {
		t.Fatal("on-demand enable launched subprocess")
	}
	raw = bytes.ReplaceAll(raw, []byte("src/adapter.py"), []byte("src/next.py"))
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
	localDevHTTP(t, base, cookie, "/"+id+"/test-connection", map[string]any{}, http.StatusForbidden)
	var result any
	if err := d.extSupervisor.Call(context.Background(), id, "example/operation", map[string]any{}, &result); !errors.Is(err, wsext.ErrTrustConsentRequired) {
		t.Fatalf("on-demand consent bypass: %v", err)
	}
	localDevAssertEditError(t, d, id)
	localDevRegisterHTTP(t, base, cookie, dir)
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), []byte("{invalid"))
	localDevHTTP(t, base, cookie, "/"+id+"/test-connection", map[string]any{}, http.StatusBadRequest)
	localDevAssertEditError(t, d, id)
	localRegistryWrite(t, filepath.Join(dir, extensionManifestName), raw)
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusOK)
	snap := localDevAssertRunning(t, d, id)
	// Stop the running adapter before moving its source directory: on Windows a
	// running subprocess holds an open handle on cmd.Dir and rejects os.Rename.
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": false}, http.StatusOK)
	wstestutil.Wait(t, "on-demand adapter process exited", func() (bool, string) {
		return !wsstate.ProcessAlive(snap.PID), fmt.Sprintf("PID %d remains alive", snap.PID)
	})
	localDevHTTP(t, base, cookie, "/"+id+"/enable", map[string]any{"enabled": true}, http.StatusOK)
	if snap, _ := d.extSupervisor.Snapshot(id); snap.Running {
		t.Fatal("on-demand re-enable launched subprocess")
	}
	parked := filepath.Join(t.TempDir(), "source")
	if err := os.Rename(dir, parked); err != nil {
		t.Fatal(err)
	}
	localDevHTTP(t, base, cookie, "/"+id+"/restart", map[string]any{}, http.StatusBadRequest)
	localDevAssertEditError(t, d, id)
	localDevHTTP(t, base, cookie, "/local/unregister", map[string]any{"id": id}, http.StatusOK)
}
