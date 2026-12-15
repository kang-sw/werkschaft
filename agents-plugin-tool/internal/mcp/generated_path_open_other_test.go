//go:build !windows

package mcp

import (
	"os"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wsstate"
)

type generatedPathStatInfo struct {
	os.FileInfo
	stat *syscall.Stat_t
}

func (s generatedPathStatInfo) Sys() any { return s.stat }

func TestGeneratedPathPOSIXIdentity(t *testing.T) {
	for _, index := range []uint64{0, 42} {
		t.Run(func() string {
			if index == 0 {
				return "zero inode"
			}
			return "zero device"
		}(), func(t *testing.T) {
			stat := &syscall.Stat_t{}
			if index != 0 {
				stat.Ino = 42
			}
			info := generatedPathStatInfo{stat: stat}
			got, err := generatedPathFileID(nil, info, info)
			if index == 0 {
				if err == nil {
					t.Fatal("zero inode accepted")
				}
			} else if err != nil || got != (wsstate.FileID{Index: index}) {
				t.Fatalf("zero device identity = %+v, %v", got, err)
			}
		})
	}
	a := generatedPathStatInfo{stat: &syscall.Stat_t{Ino: 1}}
	b := generatedPathStatInfo{stat: &syscall.Stat_t{Ino: 2}}
	if _, err := generatedPathFileID(nil, a, b); err == nil {
		t.Fatal("mismatched identity accepted")
	}
}
