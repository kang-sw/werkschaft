package holderhub_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/holderhub"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

var _ wsagent.HolderHost = (*holderhub.Hub)(nil)
var _ wsagent.HolderStopRequester = (*holderhub.Hub)(nil)
var _ wsagent.HolderCaptureNoter = (*holderhub.Hub)(nil)
var _ execjob.HostedHolders = (*holderhub.Hub)(nil)
var _ wsdashboard.HolderHost = (*holderhub.Hub)(nil)

func TestStartupHolderRunnerAndRunReuseScan(t *testing.T) {
	for _, agents := range []bool{false, true} {
		t.Run(fmt.Sprint(agents), func(t *testing.T) {
			dir := t.TempDir()
			h := holderhub.New(holderhub.Options{Legacy: wsholder.New(wsholder.Options{Dir: dir})})
			defer h.Close()
			if agents {
				r := wsagent.NewRunner(wsagent.Options{Dir: t.TempDir(), Holders: h, Log: io.Discard})
				defer r.Close()
				serving := make(chan struct{})
				close(serving)
				r.StartForPublication(nil, serving)
			} else {
				h.ScanForStartup()
			}
			// A new malformed holder would make any redundant legacy scan incomplete.
			if err := os.Mkdir(filepath.Join(dir, "late-holder"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "late-holder", "descriptor.json"), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			stale := staleLegacyScript(t, dir)
			h.ScanForStartup() // terminals' startup discovery entry point
			done := make(chan struct{})
			go func() { defer close(done); h.Run() }()
			defer func() { h.Close(); wstestutil.WaitSignal(t, "Hub.Run joined", done) }()
			wstestutil.Wait(t, "legacy startup pruning after reused scan", func() (bool, string) {
				_, err := os.Stat(stale)
				return os.IsNotExist(err), fmt.Sprint(err)
			})
			if h.Snapshot().Incomplete {
				t.Fatal("startup repeated legacy scan")
			}
		})
	}
}

func staleLegacyScript(t *testing.T, dir string) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(bin, "holder-old.py")
	if err := os.WriteFile(stale, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	return stale
}
