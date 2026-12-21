package wsmeta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// VisitHolderRecords streams the authoritative agent records of dashboard
// directory dir to visit. It never opens the metadata store writable, applies
// schema, copies files, or creates sidecars or locks. A durable private record
// always wins over a common or legacy projection of the same reply-id. When
// the import marker completed, common SQLite records are authoritative and
// frozen legacy files are ignored. When the metadata store is absent or its
// import marker is incomplete, effective common SQLite records and legacy
// sessions/*/agent.json records are both enumerated; if both name the same
// reply-id they must agree on identity and holder-relevant fields, otherwise
// preflight fails closed as ambiguous. Any unreadable, incomplete, malformed,
// future-schema, orphaned/gapped delta, unsafe symbolic-link session or
// unstable input fails closed without echoing record contents (which hold
// session credentials) in the error.
func VisitHolderRecords(ctx context.Context, dir string, visit func(replyID string, raw json.RawMessage) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if dir == "" {
		return fmt.Errorf("wsmeta: holder records: empty dashboard directory")
	}
	if visit == nil {
		return fmt.Errorf("wsmeta: holder records: nil visitor")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records: resolve directory: %w", err)
	}
	info, err := wsstate.Stat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: not a directory", dir)
	}
	dbPath := filepath.Join(abs, DBName)
	dbStamp, err := statHolderRegular(dbPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
	}
	if !dbStamp.exists {
		present, err := holderSidecarPresent(dbPath)
		if err != nil {
			return fmt.Errorf("wsmeta: holder records in %s are unreadable: %w", dir, err)
		}
		if present {
			return fmt.Errorf("wsmeta: holder records in %s are uncertain: database sidecar exists without a database", dir)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return visitHolderIterator(ctx, &holderLegacyIter{dir: abs}, visit)
	}
	return visitHolderSQLite(ctx, abs, dbPath, visit)
}

type holderRecord struct {
	id              string
	raw             json.RawMessage
	shape           holderRecordShape
	agentPresent    bool
	registrationRaw []byte
	hasRegistration bool
}

type holderRecordIter interface {
	next(ctx context.Context) (holderRecord, bool, error)
}

func visitHolderIterator(ctx context.Context, iter holderRecordIter, visit func(string, json.RawMessage) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		rec, ok, err := iter.next(ctx)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if err := visit(rec.id, rec.raw); err != nil {
			return err
		}
	}
}

type holderSourceCursor struct {
	it  holderRecordIter
	rec holderRecord
	ok  bool
}

func advanceHolderSource(ctx context.Context, src *holderSourceCursor) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	rec, ok, err := src.it.next(ctx)
	if err != nil {
		return err
	}
	src.rec, src.ok = rec, ok
	return nil
}

// mergeHolderIters streams reply-id ordered sources. The durable source wins
// when it names the same reply-id as any projection. Projections that disagree
// for the same reply-id are ambiguous and fail closed.
func mergeHolderIters(ctx context.Context, visit func(string, json.RawMessage) error, durable holderRecordIter, projections ...holderRecordIter) error {
	sources := make([]holderSourceCursor, 0, 1+len(projections))
	hasDurable := durable != nil
	if hasDurable {
		sources = append(sources, holderSourceCursor{it: durable})
	}
	for _, it := range projections {
		if it != nil {
			sources = append(sources, holderSourceCursor{it: it})
		}
	}
	for i := range sources {
		if err := advanceHolderSource(ctx, &sources[i]); err != nil {
			return err
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		minID := ""
		found := false
		for i := range sources {
			if !sources[i].ok {
				continue
			}
			if !found || sources[i].rec.id < minID {
				minID = sources[i].rec.id
				found = true
			}
		}
		if !found {
			return nil
		}
		matched := make([]int, 0, len(sources))
		chosen := -1
		for i := range sources {
			if sources[i].ok && sources[i].rec.id == minID {
				matched = append(matched, i)
				if chosen < 0 {
					chosen = i
				}
			}
		}
		agentMatched := make([]int, 0, len(matched))
		for _, idx := range matched {
			if sources[idx].rec.agentPresent {
				agentMatched = append(agentMatched, idx)
			}
		}
		if chosen >= 0 && !sources[chosen].rec.agentPresent && len(agentMatched) > 0 {
			chosen = agentMatched[0]
		}
		if !(hasDurable && chosen == 0) && len(agentMatched) > 1 {
			first := sources[agentMatched[0]].rec.shape
			for _, idx := range agentMatched[1:] {
				if sources[idx].rec.shape != first {
					return fmt.Errorf("wsmeta: holder record %s is ambiguous: authoritative sources disagree", minID)
				}
			}
		}
		if err := visit(minID, sources[chosen].rec.raw); err != nil {
			return err
		}
		for _, idx := range matched {
			if err := advanceHolderSource(ctx, &sources[idx]); err != nil {
				return err
			}
		}
	}
}

type holderLegacyIter struct {
	dir     string
	loaded  bool
	entries []os.DirEntry
	idx     int
	// readRegistration makes the same single sessions/* traversal also read
	// each session's registration.json (candidate mode). It is off for
	// VisitHolderRecords, whose behavior and failures stay unchanged.
	readRegistration bool
}

func (it *holderLegacyIter) load() error {
	if it.loaded {
		return nil
	}
	it.loaded = true
	sessionsPath := filepath.Join(it.dir, sessionsDirName)
	info, err := wsstate.Lstat(sessionsPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("wsmeta: holder legacy sessions in %s are unreadable: %w", it.dir, err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("wsmeta: holder legacy sessions in %s are unsafe: symbolic link", it.dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("wsmeta: holder legacy sessions in %s are unreadable: not a directory", it.dir)
	}
	entries, err := wsstate.ReadDir(sessionsPath)
	if err != nil {
		return fmt.Errorf("wsmeta: holder legacy sessions in %s are unreadable: %w", it.dir, err)
	}
	it.entries = entries
	return nil
}

func (it *holderLegacyIter) next(ctx context.Context) (holderRecord, bool, error) {
	if err := ctx.Err(); err != nil {
		return holderRecord{}, false, err
	}
	if err := it.load(); err != nil {
		return holderRecord{}, false, err
	}
	for it.idx < len(it.entries) {
		if err := ctx.Err(); err != nil {
			return holderRecord{}, false, err
		}
		entry := it.entries[it.idx]
		it.idx++
		id := entry.Name()
		if !replyIDPattern.MatchString(id) {
			continue
		}
		sessionDir := filepath.Join(it.dir, sessionsDirName, id)
		sessionInfo, err := wsstate.Lstat(sessionDir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return holderRecord{}, false, fmt.Errorf("wsmeta: holder legacy session %s is unreadable: %w", id, err)
		}
		if sessionInfo.Mode()&fs.ModeSymlink != 0 {
			return holderRecord{}, false, fmt.Errorf("wsmeta: holder legacy session %s is unsafe: symbolic link", id)
		}
		if !sessionInfo.IsDir() {
			continue
		}
		raw, shape, agentPresent, err := it.readAgent(ctx, sessionDir, id)
		if err != nil {
			return holderRecord{}, false, err
		}
		var registrationRaw []byte
		var hasRegistration bool
		if it.readRegistration {
			registrationRaw, hasRegistration, err = it.readRegistrationFile(sessionDir, id)
			if err != nil {
				return holderRecord{}, false, err
			}
		}
		if !agentPresent && !hasRegistration {
			continue
		}
		if !agentPresent && !it.readRegistration {
			continue
		}
		return holderRecord{id: id, raw: json.RawMessage(raw), shape: shape, agentPresent: agentPresent, registrationRaw: registrationRaw, hasRegistration: hasRegistration}, true, nil
	}
	return holderRecord{}, false, nil
}

func (it *holderLegacyIter) readAgent(ctx context.Context, sessionDir, id string) ([]byte, holderRecordShape, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, holderRecordShape{}, false, err
	}
	path := filepath.Join(sessionDir, "agent.json")
	before, err := wsstate.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, holderRecordShape{}, false, nil
	}
	if err != nil {
		return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unreadable: %w", id, err)
	}
	if before.Mode()&fs.ModeSymlink != 0 {
		return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unsafe: symbolic link", id)
	}
	if !before.Mode().IsRegular() {
		return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unreadable: not a regular file", id)
	}
	raw, err := readRegularFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unstable: disappeared while reading", id)
		}
		return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unreadable: %w", id, err)
	}
	after, err := wsstate.Lstat(path)
	if err != nil {
		return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unstable: %w", id, err)
	}
	if after.Mode()&fs.ModeSymlink != 0 || !wsstate.SameFileMetadata(before, after) {
		return nil, holderRecordShape{}, false, fmt.Errorf("wsmeta: holder legacy record %s is unstable: changed while reading", id)
	}
	shape, err := validateHolderRecord(id, raw)
	if err != nil {
		return nil, holderRecordShape{}, false, err
	}
	return raw, shape, true, nil
}

func (it *holderLegacyIter) readRegistrationFile(sessionDir, id string) ([]byte, bool, error) {
	path := filepath.Join(sessionDir, "registration.json")
	before, err := wsstate.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unreadable: %w", id, err)
	}
	if before.Mode()&fs.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unsafe: symbolic link", id)
	}
	if !before.Mode().IsRegular() {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unreadable: not a regular file", id)
	}
	if before.Size() > holderCandidateRegistrationLimit {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is malformed: exceeds size limit", id)
	}
	raw, err := readRegularFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unstable: disappeared while reading", id)
		}
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unreadable: %w", id, err)
	}
	if len(raw) > holderCandidateRegistrationLimit {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is malformed: exceeds size limit", id)
	}
	after, err := wsstate.Lstat(path)
	if err != nil {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unstable: %w", id, err)
	}
	if after.Mode()&fs.ModeSymlink != 0 || !wsstate.SameFileMetadata(before, after) {
		return nil, false, fmt.Errorf("wsmeta: holder legacy registration %s is unstable: changed while reading", id)
	}
	return raw, true, nil
}

// holderRecordShape covers only the record's identity and the fields that
// describe its holder association and lifecycle. Unrelated history and
// credentials stay opaque in the raw JSON passed to the visitor.
type holderRecordShape struct {
	SchemaVersion     int    `json:"schema_version"`
	ReplyID           string `json:"reply_id"`
	WSKey             string `json:"ws_session_key"`
	Root              string `json:"root"`
	Backend           string `json:"backend"`
	BackendSessionID  string `json:"backend_session_id"`
	HolderID          string `json:"holder_id"`
	HolderSeq         uint64 `json:"holder_seq"`
	Lead              bool   `json:"lead"`
	TurnOpen          bool   `json:"turn_open"`
	MCPHolder         string `json:"mcp_holder_id"`
	HostPID           int    `json:"host_pid"`
	ClosedAt          string `json:"closed_at"`
	HandedOffAt       string `json:"handed_off_at"`
	NativeDiscardedAt string `json:"native_discarded_at"`
}

func holderMalformed(replyID string) error {
	return fmt.Errorf("wsmeta: holder record %s is malformed: not a JSON object or invalid member", replyID)
}

func holderFuture(replyID string, version int) error {
	return fmt.Errorf("wsmeta: holder record %s has future schema_version %d", replyID, version)
}

func holderIncomplete(replyID string) error {
	return fmt.Errorf("wsmeta: holder record %s is incomplete: not a complete agent record", replyID)
}

func parseHolderShape(replyID string, raw []byte) (holderRecordShape, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return holderRecordShape{}, holderMalformed(replyID)
	}
	var shape holderRecordShape
	if err := json.Unmarshal(trimmed, &shape); err != nil {
		return holderRecordShape{}, holderMalformed(replyID)
	}
	if shape.SchemaVersion > SchemaVersion {
		return holderRecordShape{}, holderFuture(replyID, shape.SchemaVersion)
	}
	if shape.SchemaVersion < 0 {
		return holderRecordShape{}, holderMalformed(replyID)
	}
	return shape, nil
}

func validateHolderPatch(replyID string, raw []byte) error {
	_, err := parseHolderShape(replyID, raw)
	return err
}

func validateHolderRecord(replyID string, raw []byte) (holderRecordShape, error) {
	shape, err := parseHolderShape(replyID, raw)
	if err != nil {
		return holderRecordShape{}, err
	}
	if shape.ReplyID != replyID || shape.WSKey == "" || shape.Root == "" {
		return holderRecordShape{}, holderIncomplete(replyID)
	}
	return shape, nil
}
