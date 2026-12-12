package main

import (
	"math"
	"math/bits"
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
