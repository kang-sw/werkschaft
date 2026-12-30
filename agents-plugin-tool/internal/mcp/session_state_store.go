package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/kang-sw/devenv/internal/wswhiteboard"
)

// --- store-bound read-modify-write wrappers ----------------------------------

// mutateRecord runs fn against the session record for sessionKey under the
// key's process-wide per-key lock, and persists the parts in write atomically,
// reading key identity and those parts from sessions.db first. It is the
// shared read-modify-write primitive for every session record mutation, so fn
// must change only fields of the parts it names: a change to any other part is
// not written.
func (s *sessionStore) mutateRecord(sessionKey string, write recordPart, fn func(*sessionRecord) error) error {
	return s.mutateRecordParts(sessionKey, write, write, fn)
}

// mutateRecordParts is mutateRecord for an fn that also reads parts it does
// not write: read and write are both loaded, only write is persisted.
//
// Whiteboard writes go to the board DB. fn returning errRecordUnchanged writes
// nothing.
func (s *sessionStore) mutateRecordParts(sessionKey string, read, write recordPart, fn func(*sessionRecord) error) error {
	return s.mutateRecordPartsObserved(sessionKey, read, write, fn, nil)
}

// boardMutationObservation is transient evidence from the actual boundaries,
// independent of the callback's success and the enclosing mutation's error.
type boardMutationObservation struct {
	Committed bool
}

// mutateRecordPartsObserved observes a successfully applied board mutation
// independently of any session state error. Project to other stores after
// returning, outside the session and board locks.
func (s *sessionStore) mutateRecordPartsObserved(sessionKey string, read, write recordPart, fn func(*sessionRecord) error, observation *boardMutationObservation) error {
	var writeBoard boardWriter
	if write&partWhiteboard != 0 {
		writeBoard = func(record *sessionRecord, key string, legacy legacyBoardReader) error {
			return s.mutateWhiteboard(record, key, legacy, fn)
		}
	}
	return s.mutateRecordPartsWith(sessionKey, read, write, fn, writeBoard, observation)
}

// applyWhiteboardObserved is mutateRecordPartsObserved for one
// whiteboard.update command batch, a partWhiteboard read and write: it commits
// through BoardDB.Apply (see applyWhiteboard) and reports the batch's outcome
// and problems. A refused batch returns errWhiteboardRefused.
func (s *sessionStore) applyWhiteboardObserved(sessionKey string, batch whiteboardBatch, observation *boardMutationObservation) (wswhiteboard.Outcome, []string, error) {
	var (
		outcome  wswhiteboard.Outcome
		problems []string
	)
	writeBoard := func(record *sessionRecord, key string, legacy legacyBoardReader) error {
		var err error
		outcome, problems, err = s.applyWhiteboard(record, key, legacy, batch)
		return err
	}
	err := s.mutateRecordPartsWith(sessionKey, partWhiteboard, partWhiteboard, nil, writeBoard, observation)
	return outcome, problems, err
}

// boardWriter commits a record's board write in place of opening the board;
// see mutateRecordPartsWith.
type boardWriter func(record *sessionRecord, key string, legacy legacyBoardReader) error

// mutateRecordPartsWith is mutateRecordPartsObserved with the board write
// supplied: writeBoard runs for a write naming partWhiteboard (fn then runs
// only through writeBoard), and fn runs directly otherwise.
func (s *sessionStore) mutateRecordPartsWith(sessionKey string, read, write recordPart, fn func(*sessionRecord) error, writeBoard boardWriter, observation *boardMutationObservation) error {
	if !sessionKeyFilenamePattern.MatchString(sessionKey) {
		return fmt.Errorf("session key not found: %s", sessionKey)
	}
	d, err := s.dirs()
	if err != nil {
		return err
	}
	unlock := s.lockSessionKey(d, sessionKey)
	defer unlock()
	openBoard := s.openWhiteboard
	if write&partWhiteboard != 0 {
		openBoard = func(record *sessionRecord, key string, _ io.Writer, legacy legacyBoardReader) error {
			err := writeBoard(record, key, legacy)
			if err == nil && observation != nil {
				observation.Committed = true
			}
			return err
		}
	}
	record, err := s.loadRecordWithBoard(d, sessionKey, read|write, nil, openBoard)
	if errors.Is(err, errSessionNotFound) {
		return fmt.Errorf("session key not found: %s", sessionKey)
	}
	if err == nil && write&partWhiteboard == 0 {
		err = fn(&record)
	}
	if err != nil {
		if errors.Is(err, errRecordUnchanged) {
			return nil
		}
		return err
	}
	if write&^partWhiteboard != 0 {
		if err := s.writeParts(d, sessionKey, &record, write&^partWhiteboard); err != nil {
			return err
		}
	}
	s.cacheCompactionSummary(d, sessionKey, record, read|write, write)
	return nil
}

// readState returns a snapshot of the session record's identity and the parts
// in parts for read-only callers (e.g. ws.todo.list), touches the record, and
// updates compaction summary state.
func (s *sessionStore) readState(sessionKey string, parts recordPart) (sessionRecord, bool) {
	record, err := s.readStateWithError(sessionKey, parts)
	return record, err == nil
}

// readStateWithError distinguishes missing keys from unreadable records.
func (s *sessionStore) readStateWithError(sessionKey string, parts recordPart) (sessionRecord, error) {
	return s.readStateWithBoardMode(sessionKey, parts, boardReadFull)
}

// readStateWithBoardMode is readStateWithError with an explicit board
// read authority. Touch and compaction-summary semantics are identical;
// only the board opener differs.
func (s *sessionStore) readStateWithBoardMode(sessionKey string, parts recordPart, mode boardReadMode) (sessionRecord, error) {
	d, err := s.dirs()
	if err != nil {
		return sessionRecord{}, err
	}
	record, err := s.loadRecordWithBoard(d, sessionKey, parts, nil, s.openWhiteboardMode(mode))
	if err != nil {
		return sessionRecord{}, err
	}
	s.touch(d, sessionKey)
	s.cacheCompactionSummary(d, sessionKey, record, parts, 0)
	return record, nil
}

// readStateForRestore reads the parts a restore/manual/state render
// needs. An opted-in sidecar lead gets the narrow metadata-only board
// index instead of a full board snapshot; every other caller keeps the
// full read and its summaries. Errors, legacy import, touch and
// compaction semantics ride the same loader either way.
func (s *Server) readStateForRestore(sessionKey string, parts recordPart) (sessionRecord, error) {
	if parts&partWhiteboard != 0 {
		if lead, ok := s.boardSidecarLead(s.promptLeadKey(sessionKey)); ok {
			rec, err := s.sessions.readStateWithBoardMode(sessionKey, parts, boardReadIndex)
			if rec.boardIndex != nil {
				cleanseAgentRoles(rec.boardIndex, []string{sessionKey, lead.WSKey, lead.BoardSidecarKey})
			}
			return rec, err
		}
	}
	return s.sessions.readStateWithError(sessionKey, parts)
}

// setAgenda upserts an agenda blob under key.
func (s *sessionStore) setAgenda(sessionKey, key string, value json.RawMessage) error {
	_, err := s.setAgendaNote(sessionKey, key, value)
	return err
}

// setAgendaNote upserts an agenda blob under key and returns the agenda size
// note (see agendaSizeNote) computed from the agenda as stored by this same
// write, so a concurrent mutation cannot skew the reported total.
func (s *sessionStore) setAgendaNote(sessionKey, key string, value json.RawMessage) (string, error) {
	var note string
	err := s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda[key] = value
		note = agendaSizeNote(r.Agenda)
		return nil
	})
	return note, err
}

// mergeAgendaNote applies patch to the agenda blob under key as an RFC 7396
// JSON Merge Patch inside the same mutateRecord write, and returns the agenda
// size note like setAgendaNote. A missing key or a stored non-object blob is
// patched as {}.
func (s *sessionStore) mergeAgendaNote(sessionKey, key string, patch json.RawMessage) (string, error) {
	var note string
	err := s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		var target any
		if stored, ok := r.Agenda[key]; ok {
			decoded, err := decodeJSONNumber(stored)
			if err != nil {
				return fmt.Errorf("stored agenda blob %q is not valid JSON: %w", key, err)
			}
			target = decoded
		}
		decodedPatch, err := decodeJSONNumber(patch)
		if err != nil {
			return fmt.Errorf("merge patch is not valid JSON: %w", err)
		}
		merged, err := json.Marshal(jsonMergePatch(target, decodedPatch))
		if err != nil {
			return fmt.Errorf("merged agenda blob is not JSON-encodable: %w", err)
		}
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda[key] = merged
		note = agendaSizeNote(r.Agenda)
		return nil
	})
	return note, err
}

// decodeJSONNumber decodes raw keeping numbers as json.Number, so a merge
// re-encodes untouched numeric fields without float64 rounding.
func decodeJSONNumber(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// jsonMergePatch implements RFC 7396 MergePatch(target, patch): an object
// patch merges field by field into target (a non-object target counts as {}),
// a null field removes that field, and any non-object patch replaces target.
func jsonMergePatch(target, patch any) any {
	patchObj, ok := patch.(map[string]any)
	if !ok {
		return patch
	}
	targetObj, ok := target.(map[string]any)
	if !ok {
		targetObj = map[string]any{}
	}
	for name, value := range patchObj {
		if value == nil {
			delete(targetObj, name)
			continue
		}
		targetObj[name] = jsonMergePatch(targetObj[name], value)
	}
	return targetObj
}

// clearAgenda removes the agenda blob for key. A missing key is a no-op.
func (s *sessionStore) clearAgenda(sessionKey, key string) error {
	return s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		delete(r.Agenda, key)
		if len(r.Agenda) == 0 {
			r.Agenda = nil
		}
		return nil
	})
}

// clearAllAgenda removes every agenda blob for the session. An already-empty
// agenda map is a no-op.
func (s *sessionStore) clearAllAgenda(sessionKey string) error {
	return s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		r.Agenda = nil
		return nil
	})
}

type agendaUpdateOp struct {
	key   string
	value json.RawMessage
	merge bool
	clear bool
}

// applyAgendaUpdates applies a validated batch of agenda clears, replacements,
// and RFC 7396 merges inside one mutateRecord write (a single agenda.json touch
// per call) and returns the resulting agenda size note.
func (s *sessionStore) applyAgendaUpdates(sessionKey string, ops []agendaUpdateOp) (string, error) {
	if len(ops) == 0 {
		return "", nil
	}
	var note string
	err := s.mutateRecord(sessionKey, partAgenda, func(r *sessionRecord) error {
		for _, op := range ops {
			switch {
			case op.clear:
				delete(r.Agenda, op.key)
				if len(r.Agenda) == 0 {
					r.Agenda = nil
				}
			case op.merge:
				var target any
				if stored, ok := r.Agenda[op.key]; ok {
					decoded, err := decodeJSONNumber(stored)
					if err != nil {
						return fmt.Errorf("stored agenda blob %q is not valid JSON: %w", op.key, err)
					}
					target = decoded
				}
				decodedPatch, err := decodeJSONNumber(op.value)
				if err != nil {
					return fmt.Errorf("merge patch for %q is not valid JSON: %w", op.key, err)
				}
				merged, err := json.Marshal(jsonMergePatch(target, decodedPatch))
				if err != nil {
					return fmt.Errorf("merged agenda blob %q is not JSON-encodable: %w", op.key, err)
				}
				if r.Agenda == nil {
					r.Agenda = map[string]json.RawMessage{}
				}
				r.Agenda[op.key] = merged
			default:
				if r.Agenda == nil {
					r.Agenda = map[string]json.RawMessage{}
				}
				r.Agenda[op.key] = op.value
			}
		}
		note = agendaSizeNote(r.Agenda)
		return nil
	})
	return note, err
}

// enterMode stores the typed payload as an agenda blob under agendaKey and
// replaces the entire todo list with todos. This is the single write behind
// every ws.route.resolve_* tool: agenda update and todo replacement land in
// one s.mu critical section, so no reader in this process observes a
// half-applied mode switch. They are two part files, though, so a reader in
// another process can, for the moment between the two renames.
func (s *sessionStore) enterMode(sessionKey, agendaKey string, payload json.RawMessage, todos []todoItem) error {
	return s.mutateRecord(sessionKey, partAgenda|partTodos, func(r *sessionRecord) error {
		if r.Agenda == nil {
			r.Agenda = map[string]json.RawMessage{}
		}
		r.Agenda[agendaKey] = payload
		r.Todos = todos
		return nil
	})
}

// mutateTodos applies a pure list mutation to the stored todo list.
func (s *sessionStore) mutateTodos(sessionKey string, fn func([]todoItem) ([]todoItem, error)) error {
	return s.mutateRecord(sessionKey, partTodos, func(r *sessionRecord) error {
		next, err := fn(r.Todos)
		if err != nil {
			return err
		}
		r.Todos = next
		return nil
	})
}

func (s *sessionStore) mutateTodosResult(sessionKey string, fn func([]todoItem) ([]todoItem, error)) ([]todoItem, error) {
	var updated []todoItem
	if err := s.mutateRecord(sessionKey, partTodos, func(r *sessionRecord) error {
		next, err := fn(r.Todos)
		if err != nil {
			return err
		}
		r.Todos = next
		updated = append([]todoItem(nil), next...)
		return nil
	}); err != nil {
		return nil, err
	}
	return updated, nil
}
