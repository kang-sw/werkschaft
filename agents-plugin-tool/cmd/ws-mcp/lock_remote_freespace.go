package main

import (
	"fmt"
	"math"
	"math/bits"
	"os"
	"path/filepath"
)

// remoteAvailableBytes (per-OS files) reports the filesystem bytes available to
// the calling user at path through one statfs/GetDiskFreeSpaceEx syscall: no
// df subprocess, no directory walk. Errors are *fs.PathError values wrapping
// the OS errno, so os.IsNotExist identifies a missing path on every platform.

// statfsAvailable multiplies available blocks by the block size, clamping to
// MaxInt64 so callers can compare against int64 byte limits without overflow.
func statfsAvailable(blocks, blockSize uint64) int64 {
	hi, lo := bits.Mul64(blocks, blockSize)
	if hi != 0 || lo > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(lo)
}

func remoteSaturatingBytes(a, b int64) int64 {
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func remoteHumanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	value := float64(n)
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		value /= 1024
		if value < 1024 || unit == "EiB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
	}
	panic("unreachable")
}

// Entry checks use only filesystem queries, walking ancestors only when the
// root has not been created yet. Every outcome is advisory: the job continues.
func remoteEntryFreeSpaceNotice(root string, warn int64, free func(string) (int64, error)) string {
	if warn <= 0 {
		return ""
	}
	path := filepath.Clean(root)
	for {
		avail, err := free(path)
		if os.IsNotExist(err) {
			parent := filepath.Dir(path)
			if parent == path {
				return ""
			}
			path = parent
			continue
		}
		if err != nil {
			return fmt.Sprintf("free-space notice: cannot query the filesystem holding %s: %v; job continues", root, err)
		}
		if avail < warn {
			return fmt.Sprintf("free-space warning: %s available on the filesystem holding %s, below warn_free_bytes %s; job continues", remoteHumanBytes(avail), root, remoteHumanBytes(warn))
		}
		return ""
	}
}
