package wsproctree

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Seeds are process identities read from holder record files under the
// state directory. A seed never kills by itself: the named PID must
// still be the same incarnation (birth proof) owned by the same user,
// and a legacy Python seed must additionally carry the verified staged
// holder argv. Reading seeds is read-only; an existing but unreadable
// or malformed record is a proof gap, while a missing namespace is
// simply no seeds.

type cutoverSeed struct {
	pid          int
	legacy       bool
	holderID     string // legacy descriptor directory name
	bases        []string
	startedAt    time.Time
	hasStartedAt bool
	startTicks   uint64
	scriptHash   string // legacy only; staged script name derives from it
}

const (
	cutoverSeedMaxFile  = 64 << 10
	cutoverSeedMaxDir   = 10000
	cutoverLegacyDir    = "holders"
	cutoverLegacyBin    = "bin"
	cutoverGoHoldersDir = "holders-go"
	cutoverDashboardDir = "dashboard"
)

var stagedHolderScriptName = regexp.MustCompile(`^holder-([0-9a-f]+)\.py$`)

// readCutoverSeeds reads Go holder records and legacy Python holder
// descriptors under stateDir (and under its dashboard subdirectory when
// stateDir is the cache root). The combined error is nil only when
// every existing record namespace was fully readable.
func readCutoverSeeds(stateDir string) ([]cutoverSeed, error) {
	bases := []string{stateDir}
	if joined := filepath.Join(stateDir, cutoverDashboardDir); joined != stateDir {
		bases = append(bases, joined)
	}
	var seeds []cutoverSeed
	var errs []error
	for _, base := range bases {
		legacy, err := readLegacyHolderSeeds(base)
		seeds = append(seeds, legacy...)
		if err != nil {
			errs = append(errs, err)
		}
		goSeeds, err := readGoHolderSeeds(base)
		seeds = append(seeds, goSeeds...)
		if err != nil {
			errs = append(errs, err)
		}
	}
	// A stateless synthetic table (unit tests without a state tree)
	// still yields seed paths for argv matching via bases above.
	return seeds, errors.Join(errs...)
}

type legacyDescriptor struct {
	ID         string  `json:"id"`
	PID        int     `json:"pid"`
	StartedAt  float64 `json:"started_at"`
	StartTicks uint64  `json:"start_ticks,omitempty"`
	ScriptHash string  `json:"script_hash"`
}

func readLegacyHolderSeeds(base string) ([]cutoverSeed, error) {
	dir := filepath.Join(base, cutoverLegacyDir)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("wsproctree: legacy holders namespace %s is unreadable: %w", dir, err)
	}
	if len(entries) > cutoverSeedMaxDir {
		return nil, fmt.Errorf("%w: legacy holders namespace %s exceeds %d entries", ErrIncompleteProof, dir, cutoverSeedMaxDir)
	}
	var seeds []cutoverSeed
	var errs []error
	for _, entry := range entries {
		name := entry.Name()
		if name == cutoverLegacyBin || !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, name, "descriptor.json")
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue // orphan holder directory: no live-process claim
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("wsproctree: legacy holder descriptor %s is unreadable: %w", path, err))
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			errs = append(errs, fmt.Errorf("wsproctree: legacy holder descriptor %s is not a regular file", path))
			continue
		}
		var desc legacyDescriptor
		if err := readCutoverSeedJSON(path, &desc); err != nil {
			errs = append(errs, err)
			continue
		}
		if desc.PID <= 0 || desc.ID != name || desc.StartedAt <= 0 {
			errs = append(errs, fmt.Errorf("wsproctree: legacy holder descriptor %s is invalid", path))
			continue
		}
		sec := int64(desc.StartedAt)
		nsec := int64((desc.StartedAt - float64(sec)) * float64(time.Second))
		seeds = append(seeds, cutoverSeed{
			pid:          desc.PID,
			legacy:       true,
			holderID:     name,
			bases:        []string{base},
			startedAt:    time.Unix(sec, nsec).UTC(),
			hasStartedAt: true,
			startTicks:   desc.StartTicks,
			scriptHash:   strings.ToLower(desc.ScriptHash),
		})
	}
	return seeds, errors.Join(errs...)
}

type goHolderRecord struct {
	PID        int    `json:"pid"`
	StartedAt  string `json:"started_at"`
	StartTicks uint64 `json:"start_ticks,omitempty"`
	BinaryHash string `json:"binary_hash"`
}

func readGoHolderSeeds(base string) ([]cutoverSeed, error) {
	dirs := []string{
		filepath.Join(base, cutoverGoHoldersDir),
		filepath.Join(base, cutoverGoHoldersDir, "pty"),
		filepath.Join(base, cutoverGoHoldersDir, "shards"),
	}
	var seeds []cutoverSeed
	var errs []error
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("wsproctree: go holders namespace %s is unreadable: %w", dir, err))
			continue
		}
		if len(entries) > cutoverSeedMaxDir {
			errs = append(errs, fmt.Errorf("%w: go holders namespace %s exceeds %d entries", ErrIncompleteProof, dir, cutoverSeedMaxDir))
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			info, err := os.Lstat(path)
			if err != nil {
				errs = append(errs, fmt.Errorf("wsproctree: go holder record %s is unreadable: %w", path, err))
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
				errs = append(errs, fmt.Errorf("wsproctree: go holder record %s is not a regular file", path))
				continue
			}
			var rec goHolderRecord
			if err := readCutoverSeedJSON(path, &rec); err != nil {
				errs = append(errs, err)
				continue
			}
			if rec.PID <= 0 {
				errs = append(errs, fmt.Errorf("wsproctree: go holder record %s is invalid", path))
				continue
			}
			seed := cutoverSeed{pid: rec.PID, bases: []string{base}}
			if rec.StartedAt != "" {
				t, err := time.Parse(time.RFC3339Nano, rec.StartedAt)
				if err != nil {
					errs = append(errs, fmt.Errorf("wsproctree: go holder record %s has an unreadable start time: %w", path, err))
					continue
				}
				seed.startedAt = t
				seed.hasStartedAt = true
			}
			seed.startTicks = rec.StartTicks
			if !seed.hasStartedAt && seed.startTicks == 0 {
				errs = append(errs, fmt.Errorf("wsproctree: go holder record %s carries no start identity", path))
				continue
			}
			seeds = append(seeds, seed)
		}
	}
	return seeds, errors.Join(errs...)
}

func readCutoverSeedJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("wsproctree: holder record %s is unreadable: %w", path, err)
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, cutoverSeedMaxFile+1))
	if err != nil {
		return fmt.Errorf("wsproctree: holder record %s is unreadable: %w", path, err)
	}
	if len(b) > cutoverSeedMaxFile {
		return fmt.Errorf("wsproctree: holder record %s exceeds %d bytes", path, cutoverSeedMaxFile)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("wsproctree: holder record %s is malformed: %w", path, err)
	}
	return nil
}

// cutoverSeedMatch reports whether p is the live incarnation a seed
// describes. The returned gap, when non-empty, explains why a seed
// whose PID is alive could not be argv-verified (legacy Python only).
// A seed whose PID died or was reused matches nothing and is not a gap.
func cutoverSeedMatch(p ProcInfo, seeds []cutoverSeed) (match bool, gap string) {
	for _, seed := range seeds {
		if !birthMatchesSeed(p, seed) {
			continue
		}
		if !seed.legacy {
			return true, ""
		}
		if !p.CmdlineKnown {
			gap = "legacy holder command line is unverifiable"
			continue
		}
		if legacyHolderArgvMatches(p.Cmdline, seed) {
			return true, ""
		}
		gap = "legacy holder command line does not match the verified staged argv"
	}
	return false, gap
}

// legacyHolderArgvMatches verifies the historical Python holder launch:
//
//	<python> [prefix args] <stateDir>/holders/bin/holder-<hash>.py
//	    --dir <stateDir>/holders/<id> --id <id> [--session ...] [...]
//
// Direct execution (argv0 is the script itself, via its shebang) is also
// accepted. The staged script's hash fragment must be a prefix of the
// descriptor's script_hash when the descriptor carries one.
func legacyHolderArgvMatches(argv []string, seed cutoverSeed) bool {
	if len(argv) == 0 || seed.holderID == "" {
		return false
	}
	for _, base := range seed.bases {
		binDir := filepath.Join(base, cutoverLegacyDir, cutoverLegacyBin)
		wantDir := filepath.Join(base, cutoverLegacyDir, seed.holderID)
		scriptIdx := -1
		for i, arg := range argv {
			if !cutoverPathEqual(filepath.Dir(arg), binDir) {
				continue
			}
			m := stagedHolderScriptName.FindStringSubmatch(filepath.Base(arg))
			if m == nil {
				continue
			}
			if seed.scriptHash != "" && !strings.HasPrefix(seed.scriptHash, m[1]) && !strings.HasPrefix(m[1], seed.scriptHash) {
				continue
			}
			scriptIdx = i
			break
		}
		if scriptIdx < 0 {
			continue
		}
		if scriptIdx > 0 && !isPythonImageName(argv[0]) && !cutoverPathEqual(argv[0], argv[scriptIdx]) {
			continue
		}
		if scriptIdx == 0 && !cutoverPathEqual(argv[0], argv[scriptIdx]) {
			continue
		}
		for i := scriptIdx + 1; i+1 < len(argv); i++ {
			if argv[i] == "--dir" && cutoverPathEqual(argv[i+1], wantDir) {
				return true
			}
		}
	}
	return false
}

// cutoverPathEqual compares paths after cleaning, with a symlink-
// resolved comparison as a fallback (macOS /tmp layouts).
func cutoverPathEqual(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, ea := filepath.EvalSymlinks(a)
	rb, eb := filepath.EvalSymlinks(b)
	return ea == nil && eb == nil && filepath.Clean(ra) == filepath.Clean(rb)
}
