package wsdashboard

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	companionSoulSchema         = "ws-companion-soul/v1"
	companionSoulZipMaxBytes    = 16 << 20 // 16 MiB uncompressed ZIP import cap
	companionSoulZipMaxFiles    = 256
	companionSoulZipMaxFileSize = 2 << 20
)

type soulZipManifest struct {
	Schema     string `json:"schema"`
	SoulID     string `json:"soul_id"`
	ExportedAt string `json:"exported_at"`
}

// SoulImportResult reports what a Portable Soul ZIP import applied.
type SoulImportResult struct {
	SoulID         string `json:"soulId"`
	ImportedShards int    `json:"importedShards"`
	MergedEntries  int    `json:"mergedEntries"`
	UpdatedPersona bool   `json:"updatedPersona"`
	UpdatedProfile bool   `json:"updatedProfile"`
}

// ExportZIP packages only the Portable Soul files (manifest.json, persona.md,
// profile.md, and log/YYYY-MM-<machine-id>.jsonl) into an in-memory ZIP.
// Machine-local episodes DB and any unrelated files are strictly excluded.
func (s *CompanionSoulStore) ExportZIP(customDir, rawSoulID string) ([]byte, string, error) {
	root, err := s.ResolveRootDir(customDir)
	if err != nil {
		return nil, "", err
	}
	soulID, err := ResolveSoulID(rawSoulID)
	if err != nil {
		return nil, "", err
	}
	// Export reads only what exists; it never creates the Soul. An inherited
	// persona is not exported: it stays live with the pack or official default.
	if _, err := s.Load(customDir, soulID, 1); err != nil {
		return nil, "", err
	}

	soulDir := filepath.Join(root, soulID)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	manifestBytes, err := json.MarshalIndent(soulZipManifest{
		Schema:     companionSoulSchema,
		SoulID:     soulID,
		ExportedAt: s.now().UTC().Format(time.RFC3339),
	}, "", "  ")
	if err != nil {
		return nil, "", err
	}
	if err := writeZipBytes(zw, "manifest.json", append(manifestBytes, '\n')); err != nil {
		return nil, "", err
	}

	for _, docName := range []string{"persona.md", "profile.md"} {
		data, exists, err := readOptionalRegularFile(filepath.Join(soulDir, docName), companionSoulDocMaxBytes)
		if err != nil {
			return nil, "", err
		}
		if exists {
			if err := writeZipBytes(zw, docName, []byte(data)); err != nil {
				return nil, "", err
			}
		}
	}

	logDir := filepath.Join(soulDir, "log")
	if dirEntries, err := os.ReadDir(logDir); err == nil {
		names := make([]string, 0, len(dirEntries))
		for _, de := range dirEntries {
			if de.IsDir() || de.Type()&fs.ModeSymlink != 0 {
				continue
			}
			if companionShardFilePattern.MatchString(de.Name()) {
				names = append(names, de.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			raw, err := os.ReadFile(filepath.Join(logDir, name))
			if err != nil {
				return nil, "", err
			}
			if err := writeZipBytes(zw, "log/"+name, raw); err != nil {
				return nil, "", err
			}
		}
	}

	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), fmt.Sprintf("companion-soul-%s.zip", soulID), nil
}

// ImportZIP validates and imports a hardened Portable Soul ZIP archive into
// targetSoulID (or the archive manifest's soul_id when targetSoulID is empty).
// Rejects Zip Slip paths, symlinks, oversize payloads, and non-Soul files
// (such as .sqlite databases). Shards are merged without overwriting existing
// entries; persona.md/profile.md are preserved unless overwrite is true.
func (s *CompanionSoulStore) ImportZIP(customDir, rawTargetSoulID string, zipBytes []byte, overwrite bool) (SoulImportResult, error) {
	if len(zipBytes) == 0 {
		return SoulImportResult{}, errors.New("empty zip payload")
	}
	if int64(len(zipBytes)) > companionSoulZipMaxBytes {
		return SoulImportResult{}, fmt.Errorf("zip archive exceeds %d bytes", companionSoulZipMaxBytes)
	}
	root, err := s.ResolveRootDir(customDir)
	if err != nil {
		return SoulImportResult{}, err
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return SoulImportResult{}, fmt.Errorf("invalid zip archive: %w", err)
	}
	if len(zr.File) > companionSoulZipMaxFiles {
		return SoulImportResult{}, fmt.Errorf("zip archive exceeds %d file limit", companionSoulZipMaxFiles)
	}

	var (
		totalBytes    int64
		manifest      *soulZipManifest
		personaBytes  []byte
		hasPersona    bool
		profileBytes  []byte
		hasProfile    bool
		shardPayloads = map[string][]byte{}
	)

	for _, zf := range zr.File {
		if zf.Mode()&fs.ModeSymlink != 0 {
			return SoulImportResult{}, fmt.Errorf("zip archive must not contain symlinks: %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			continue
		}
		name, err := validateSoulZipEntryPath(zf.Name)
		if err != nil {
			return SoulImportResult{}, err
		}
		data, err := readBoundedZipFile(zf, companionSoulZipMaxFileSize, &totalBytes, companionSoulZipMaxBytes)
		if err != nil {
			return SoulImportResult{}, err
		}
		switch {
		case name == "manifest.json":
			var m soulZipManifest
			if err := json.Unmarshal(data, &m); err != nil {
				return SoulImportResult{}, fmt.Errorf("invalid manifest.json: %w", err)
			}
			if m.Schema != "" && m.Schema != companionSoulSchema {
				return SoulImportResult{}, fmt.Errorf("unsupported soul archive schema %q", m.Schema)
			}
			manifest = &m
		case name == "persona.md":
			if !utf8.Valid(data) || len(data) > companionSoulDocMaxBytes {
				return SoulImportResult{}, errors.New("invalid or oversize persona.md in archive")
			}
			personaBytes = data
			hasPersona = true
		case name == "profile.md":
			if !utf8.Valid(data) || len(data) > companionSoulDocMaxBytes {
				return SoulImportResult{}, errors.New("invalid or oversize profile.md in archive")
			}
			profileBytes = data
			hasProfile = true
		case strings.HasPrefix(name, "log/"):
			shardName := strings.TrimPrefix(name, "log/")
			if !companionShardFilePattern.MatchString(shardName) {
				return SoulImportResult{}, fmt.Errorf("invalid shard file name %q in archive", name)
			}
			shardPayloads[shardName] = data
		default:
			return SoulImportResult{}, fmt.Errorf("unexpected file %q in soul archive", name)
		}
	}

	if !hasPersona && !hasProfile && len(shardPayloads) == 0 {
		return SoulImportResult{}, errors.New("soul archive contains no persona, profile, or shard files")
	}

	targetIDRaw := strings.TrimSpace(rawTargetSoulID)
	if targetIDRaw == "" && manifest != nil && manifest.SoulID != "" {
		targetIDRaw = manifest.SoulID
	}
	soulID, err := ResolveSoulID(targetIDRaw)
	if err != nil {
		return SoulImportResult{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	soulDir := filepath.Join(root, soulID)
	logDir := filepath.Join(soulDir, "log")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return SoulImportResult{}, err
	}

	var res SoulImportResult
	res.SoulID = soulID

	if hasPersona {
		personaPath := filepath.Join(soulDir, "persona.md")
		_, statErr := os.Stat(personaPath)
		if overwrite || errors.Is(statErr, os.ErrNotExist) {
			if err := writeAtomicPrivateFile(personaPath, personaBytes); err != nil {
				return SoulImportResult{}, err
			}
			res.UpdatedPersona = true
		}
	}
	if hasProfile {
		profilePath := filepath.Join(soulDir, "profile.md")
		_, statErr := os.Stat(profilePath)
		if overwrite || errors.Is(statErr, os.ErrNotExist) {
			if err := writeAtomicPrivateFile(profilePath, profileBytes); err != nil {
				return SoulImportResult{}, err
			}
			res.UpdatedProfile = true
		}
	}

	// Merge shard files cleanly: deduplicate by entry ID so importing from
	// another machine or re-importing the same archive is idempotent.
	existingEntries, existingIDs, _, err := loadSoulShards(logDir)
	if err != nil {
		return SoulImportResult{}, err
	}
	_ = existingEntries

	shardNames := make([]string, 0, len(shardPayloads))
	for name := range shardPayloads {
		shardNames = append(shardNames, name)
	}
	sort.Strings(shardNames)

	for _, name := range shardNames {
		parsed := parseShardBytes(shardPayloads[name])
		var toAppend []byte
		added := 0
		for _, entry := range parsed {
			if entry.ID != "" {
				if _, seen := existingIDs[entry.ID]; seen {
					continue
				}
				existingIDs[entry.ID] = struct{}{}
			}
			line, err := json.Marshal(entry)
			if err != nil {
				continue
			}
			toAppend = append(toAppend, line...)
			toAppend = append(toAppend, '\n')
			added++
		}
		if added == 0 {
			continue
		}
		dest := filepath.Join(logDir, name)
		f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return SoulImportResult{}, err
		}
		_, wErr := f.Write(toAppend)
		cErr := f.Close()
		if wErr != nil {
			return SoulImportResult{}, wErr
		}
		if cErr != nil {
			return SoulImportResult{}, cErr
		}
		res.ImportedShards++
		res.MergedEntries += added
	}

	// Invalidate RAM cache if this soul was cached so the next read reflects the import.
	if s.loaded && s.loadedRoot == root && s.loadedID == soulID {
		s.loaded = false
	}
	return res, nil
}

func validateSoulZipEntryPath(raw string) (string, error) {
	if raw == "" || strings.Contains(raw, `\`) || strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("unsafe zip entry path %q", raw)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", fmt.Errorf("unsafe zip entry path %q", raw)
	}
	if cleaned == "manifest.json" || cleaned == "persona.md" || cleaned == "profile.md" {
		return cleaned, nil
	}
	if strings.HasPrefix(cleaned, "log/") && !strings.Contains(strings.TrimPrefix(cleaned, "log/"), "/") {
		return cleaned, nil
	}
	return "", fmt.Errorf("disallowed file %q in soul archive", raw)
}

func readBoundedZipFile(zf *zip.File, maxFile int64, total *int64, maxTotal int64) ([]byte, error) {
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxFile+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxFile {
		return nil, fmt.Errorf("zip entry %q exceeds %d bytes", zf.Name, maxFile)
	}
	*total += int64(len(data))
	if *total > maxTotal {
		return nil, fmt.Errorf("zip archive uncompressed size exceeds %d bytes", maxTotal)
	}
	return data, nil
}

func writeZipBytes(zw *zip.Writer, name string, data []byte) error {
	w, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
