package wsruntimeupdate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// MarkerName is the file written into every staged runtime directory.
	MarkerName = "runtime-update.json"
	// QuarantineName is the shell-owned list of runtimes that failed to start.
	QuarantineName = "quarantine.json"
	lockName       = ".runtime-fetch.lock"
	downloadPrefix = ".download-"
	partialSuffix  = ".partial"
	maxJSONBytes   = 4 << 20
)

// Marker is the content of MarkerName.
type Marker struct {
	SchemaVersion int    `json:"schema_version"`
	Version       string `json:"version"`
	Channel       string `json:"channel"`
	ArchiveSHA256 string `json:"archive_sha256"`
	MinShellAPI   int    `json:"min_shell_api"`
	MCPProtocol   string `json:"mcp_protocol"`
	Platform      string `json:"platform"`
	FetchedAt     string `json:"fetched_at"`
}

type quarantineFile struct {
	SchemaVersion int `json:"schema_version"`
	Entries       []struct {
		Dir     string `json:"dir"`
		Version string `json:"version"`
	} `json:"entries"`
}

// stageName is "<version>-<first 16 hex of the archive sha256>".
func stageName(version, archiveSHA256 string) string {
	return version + "-" + archiveSHA256[:16]
}

func readSmallFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxJSONBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxJSONBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", filepath.Base(path), maxJSONBytes)
	}
	return data, nil
}

// quarantined reports whether the shell has quarantined the staged dir name.
// A missing list means nothing is quarantined; an unreadable one fails closed.
func quarantined(into, name, version string) (bool, error) {
	data, err := readSmallFile(filepath.Join(into, QuarantineName))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var list quarantineFile
	if err := json.Unmarshal(data, &list); err != nil {
		return false, fmt.Errorf("invalid %s: %w", QuarantineName, err)
	}
	for _, entry := range list.Entries {
		if entry.Dir == name || (entry.Dir == "" && entry.Version == version) {
			return true, nil
		}
	}
	return false, nil
}

// existingStage reports whether dir already holds the staged runtime for
// version and archive digest. A directory with a different or missing marker
// is an error: it is never overwritten because a daemon may run from it.
func existingStage(dir, version, archiveSHA256 string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, fmt.Errorf("%s exists and is not a directory", dir)
	}
	data, err := readSmallFile(filepath.Join(dir, MarkerName))
	if err != nil {
		return false, fmt.Errorf("existing runtime directory %s has no readable %s: %w", dir, MarkerName, err)
	}
	var marker Marker
	if err := json.Unmarshal(data, &marker); err != nil || marker.SchemaVersion != 1 ||
		marker.Version != version || !strings.EqualFold(marker.ArchiveSHA256, archiveSHA256) {
		return false, fmt.Errorf("existing runtime directory %s does not match the manifest", dir)
	}
	return true, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func requireRegular(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("runtime package is missing %s", filepath.Base(path))
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("runtime package %s is not a regular file", filepath.Base(path))
	}
	return nil
}

// validatePackage checks the unpacked package root against the manifest
// without executing anything, then makes the binary executable.
func validatePackage(root string, m Manifest, platform string) error {
	binary := filepath.Join(root, binaryName(platform))
	if err := requireRegular(binary); err != nil {
		return err
	}
	metaPath := binary + ".metadata.json"
	if err := requireRegular(metaPath); err != nil {
		return err
	}
	data, err := readSmallFile(metaPath)
	if err != nil {
		return err
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(data, &meta); err != nil {
		return fmt.Errorf("invalid runtime binary metadata: %w", err)
	}
	var schema int
	var version, digest, protocol string
	if json.Unmarshal(meta["schema_version"], &schema) != nil || schema != 1 {
		return errors.New("runtime binary metadata schema_version must be 1")
	}
	if json.Unmarshal(meta["version"], &version) != nil || version != m.Version {
		return fmt.Errorf("runtime binary metadata version %q does not match manifest version %s", version, m.Version)
	}
	if json.Unmarshal(meta["binary_sha256"], &digest) != nil || !sha256HexRE.MatchString(digest) {
		return errors.New("runtime binary metadata has no valid binary_sha256")
	}
	if raw, ok := meta["mcp_protocol"]; ok {
		if json.Unmarshal(raw, &protocol) != nil || protocol != m.MCPProtocol {
			return errors.New("runtime binary metadata mcp_protocol does not match the manifest")
		}
	}
	actual, err := fileSHA256(binary)
	if err != nil {
		return err
	}
	if actual != digest {
		return errors.New("runtime binary does not match its metadata binary_sha256")
	}
	contract := filepath.Join(root, "runtime.json")
	if err := requireRegular(contract); err != nil {
		return err
	}
	contractData, err := readSmallFile(contract)
	if err != nil {
		return err
	}
	if !json.Valid(contractData) {
		return errors.New("runtime package runtime.json is not valid JSON")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(binary, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func writeMarker(root string, marker Marker) error {
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(root, MarkerName), append(data, '\n'), 0o644)
}

// removeStaleDownloads deletes temp downloads a crashed fetch left behind.
// It runs only while the fetch lock is held.
func removeStaleDownloads(into string) {
	entries, _ := os.ReadDir(into)
	for _, entry := range entries {
		name := entry.Name()
		if entry.Type().IsRegular() && strings.HasPrefix(name, downloadPrefix) && strings.HasSuffix(name, ".tmp") {
			os.Remove(filepath.Join(into, name))
		}
	}
}
