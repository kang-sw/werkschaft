//go:build !windows && timing

package wslockremote

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Category C loopback measurement of an unchanged incremental sftp_push (real
// wall time; no standalone correctness contract). Hash-count correctness stays
// in the default suite. Run with
//
//	go test -tags timing -run '^TestSftpIncrementalMeasurement$' -v ./internal/wslockremote -args -sftp-measure-files=5000
//
// and compare the logged wall time and local/remote content-hash counts
// across revisions.
var (
	sftpMeasureFiles  = flag.Int("sftp-measure-files", 2000, "files for TestSftpIncrementalMeasurement (0 skips)")
	sftpMeasureBytes  = flag.Int("sftp-measure-bytes", 16<<10, "bytes per file for TestSftpIncrementalMeasurement")
	sftpMeasurePushes = flag.Int("sftp-measure-pushes", 3, "unchanged pushes for TestSftpIncrementalMeasurement")
)

func TestSftpIncrementalMeasurement(t *testing.T) {
	if *sftpMeasureFiles <= 0 {
		t.Skip("-sftp-measure-files=0")
	}
	fakeSyncClients(t)
	local, remote := t.TempDir(), t.TempDir()
	stamp := time.Unix(1700000000, 0)
	body := bytes.Repeat([]byte("x"), *sftpMeasureBytes)
	for i := 0; i < *sftpMeasureFiles; i++ {
		name := filepath.Join(fmt.Sprintf("d%03d", i/100), fmt.Sprintf("f%05d", i))
		for _, root := range []string{local, remote} {
			p := filepath.Join(root, name)
			mustSync(t, os.MkdirAll(filepath.Dir(p), 0755))
			mustSync(t, os.WriteFile(p, body, 0644))
			mustSync(t, os.Chtimes(p, stamp, stamp))
		}
	}
	localRoot, err := filepath.EvalSymlinks(local)
	mustSync(t, err)
	remoteRoot, err := filepath.EvalSymlinks(remote)
	mustSync(t, err)
	var mu sync.Mutex
	counts := map[string]int{}
	fileHashObserver = func(root, _ string) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(root, localRoot):
			counts["local"]++
		case strings.HasPrefix(root, remoteRoot):
			counts["remote"]++
		default:
			counts["other"]++
		}
	}
	t.Cleanup(func() { fileHashObserver = nil })
	f := newSyncFixture(t, remote)
	p := SyncPlan{LocalRoot: local, Dirs: []string{"."}, Transport: f, Profile: Profile{Host: "host"},
		Hello: Control{Features: []string{FeatureSyncV2, FeatureSyncSftp, FeatureSyncLazyHash}}}
	for i := 0; i < *sftpMeasurePushes; i++ {
		mu.Lock()
		clear(counts)
		mu.Unlock()
		start := time.Now()
		mustSync(t, (sftpSyncDriver{}).Push(f.ctx, p))
		elapsed := time.Since(start)
		mu.Lock()
		t.Logf("sftp_push unchanged files=%d bytes=%d push=%d wall=%s local_hashes=%d remote_hashes=%d other_hashes=%d",
			*sftpMeasureFiles, *sftpMeasureBytes, i+1, elapsed, counts["local"], counts["remote"], counts["other"])
		mu.Unlock()
	}
}
