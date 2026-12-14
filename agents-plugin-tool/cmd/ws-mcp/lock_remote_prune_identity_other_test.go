//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeNoSysFileInfo struct{}

func (fakeNoSysFileInfo) Name() string       { return "fake" }
func (fakeNoSysFileInfo) Size() int64        { return 0 }
func (fakeNoSysFileInfo) Mode() os.FileMode  { return 0600 }
func (fakeNoSysFileInfo) ModTime() time.Time { return time.Time{} }
func (fakeNoSysFileInfo) IsDir() bool        { return false }
func (fakeNoSysFileInfo) Sys() any           { return nil }

func TestPruneFileIdentityRequiresStatT(t *testing.T) {
	path := filepath.Join(wstestutil.CanonicalTempDir(t), "dummy")
	var fake fakeNoSysFileInfo
	if _, err := remotePruneFileIdentity(path, fake); !errors.Is(err, errRemotePruneNoIdentity) {
		t.Fatalf("err=%v want errRemotePruneNoIdentity", err)
	}
	if remotePruneSameIdentity(path, fake, remotePruneFileID{}) {
		t.Fatal("zero identity must never match capture failure")
	}
}
