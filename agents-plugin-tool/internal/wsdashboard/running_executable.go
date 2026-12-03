package wsdashboard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// RunningExecutableFile is private restart evidence, not a runtime selection
// registry. Only the daemon holding the singleton writes it. Older daemons
// ignore it; settled executables and the last record survive their runs.
const RunningExecutableFile = "last-running-executable.json"

type runningExecutable struct {
	SchemaVersion int    `json:"schema_version"`
	Executable    string `json:"executable"`
	Version       string `json:"version"`
	SHA256        string `json:"binary_sha256"`
	BuildTime     int64  `json:"build_time"`
}

// recordRunningExecutable retains the current build before publishing restart
// evidence. It is called once at startup under the daemon lock, before hosted
// processes can reconnect. No session, heartbeat or tool call writes this file.
//
// When contentHash is known (from process startup before lock contention), it
// prefers the matching content-addressed copy under <dir>/bin directly and
// refuses to record a mismatched executable if the launch path on disk (such as
// macOS's mutable bin/ws-mcp-dashboard) was concurrently overwritten.
func recordRunningExecutable(dir, exe, contentHash, version string, buildTime int64, exeInfo ...os.FileInfo) error {
	if contentHash != "" && len(contentHash) >= 16 {
		expectedStaged := filepath.Join(dir, stagedBinDir, stagedExecutableName(exe, contentHash))
		if abs, err := filepath.Abs(expectedStaged); err == nil {
			expectedStaged = abs
		}
		if info, err := wsstate.Lstat(expectedStaged); err == nil && info.Mode().IsRegular() {
			// The caller supplies only an identity stable across its startup hash.
			// A separate copy must still be verified even when size and time agree.
			same := len(exeInfo) > 0 && exeInfo[0] != nil && exeInfo[0].Mode().IsRegular() &&
				os.SameFile(exeInfo[0], info) && exeInfo[0].Size() == info.Size() &&
				exeInfo[0].ModTime().Equal(info.ModTime())
			if same {
				return writeRunningExecutableRecord(dir, expectedStaged, version, contentHash, buildTime)
			}
			if sum, err := fileSHA256(expectedStaged); err == nil && sum == contentHash {
				return writeRunningExecutableRecord(dir, expectedStaged, version, contentHash, buildTime)
			}
		}
		if err := os.MkdirAll(filepath.Dir(expectedStaged), 0o755); err != nil {
			return err
		}
		if err := copyExecutableVerified(exe, expectedStaged, contentHash); err != nil {
			return fmt.Errorf("retain running executable: %w", err)
		}
		return writeRunningExecutableRecord(dir, expectedStaged, version, contentHash, buildTime)
	}
	if contentHash != "" {
		// Preserve validation for malformed short identities without slicing them
		// into a staged filename.
		sum, err := fileSHA256(exe)
		if err != nil {
			return fmt.Errorf("retain running executable: %w", err)
		}
		if sum != contentHash {
			return fmt.Errorf("running executable %s changed on disk (got sha256 %s, want %s)", exe, sum, contentHash)
		}
	}
	staged, digest, err := stageExecutable(exe, filepath.Join(dir, stagedBinDir))
	if err != nil {
		return fmt.Errorf("retain running executable: %w", err)
	}
	staged, err = filepath.Abs(staged)
	if err != nil {
		return err
	}
	return writeRunningExecutableRecord(dir, staged, version, digest, buildTime)
}

func writeRunningExecutableRecord(dir, staged, version, digest string, buildTime int64) error {
	raw, err := json.Marshal(runningExecutable{1, staged, version, digest, buildTime})
	if err != nil {
		return err
	}
	return writePrivateFile(dir, RunningExecutableFile, append(raw, '\n'))
}
