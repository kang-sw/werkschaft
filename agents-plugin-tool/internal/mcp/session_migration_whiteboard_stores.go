package mcp

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// whiteboardMigrationArchiveMaxBytes bounds the total inflated size of a
// whiteboard archive a migration rewrites. It mirrors wswhiteboard's own
// archive limit (archiveMaxBytes), which ExportArchive and the archive load
// already enforce, so a board that exports and loads also migrates.
const whiteboardMigrationArchiveMaxBytes int64 = 128 << 20

// errWhiteboardArchiveTooLarge refuses an archive that inflates past the
// migration limit.
var errWhiteboardArchiveTooLarge = errors.New("whiteboard archive inflates past the migration limit")

// rewriteWhiteboardArchive streams archiveBytes' members into a new zip
// written to out: exact /s/<srcReplyID>/attachment/<name> URLs inside
// <topic>/log.jsonl and <topic>/panels/*.json are rewritten, reserved
// revision receipts under t2147483647/panels/ are omitted, meta.json has
// metadata_revision and stale_nudge_revision cleared (so LoadNewBoardDB
// starts with clean revision_receipts) and topics[i].log_bytes updated when a
// log's byte length changed, and every other member (including
// _mockups/*.zip) is copied byte-identical. Only one rewritten member and
// meta.json are resident at a time; meta.json is written last, once the
// rewritten log lengths are known. Members inflating past limit in total are
// refused with errWhiteboardArchiveTooLarge.
func rewriteWhiteboardArchive(out io.Writer, archiveBytes []byte, srcReplyID, dstReplyID string, limit int64) error {
	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	logLens := make(map[string]int64)
	var metaName string
	var metaRaw []byte
	var total int64

	// readMember reads f whole, counting it against limit.
	readMember := func(f *zip.File) ([]byte, error) {
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("open archive member %s: %w", f.Name, err)
		}
		raw, readErr := io.ReadAll(&io.LimitedReader{R: rc, N: limit - total + 1})
		closeErr := rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("read archive member %s: %w", f.Name, readErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close archive member %s: %w", f.Name, closeErr)
		}
		total += int64(len(raw))
		if total > limit {
			return nil, fmt.Errorf("archive member %s: %w (%d bytes)", f.Name, errWhiteboardArchiveTooLarge, limit)
		}
		return raw, nil
	}
	writeMember := func(name string, data []byte) error {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := path.Clean(strings.ReplaceAll(f.Name, `\`, "/"))
		parts := strings.Split(name, "/")
		// Omit reserved revision receipt files so destination revision_receipts starts empty.
		if len(parts) == 3 && parts[0] == whiteboardRevisionDir && parts[1] == "panels" {
			continue
		}
		switch {
		case name == "meta.json":
			raw, err := readMember(f)
			if err != nil {
				return err
			}
			metaName, metaRaw = f.Name, raw
		case len(parts) == 2 && isWhiteboardTopicDir(parts[0]) && parts[1] == "log.jsonl":
			raw, err := readMember(f)
			if err != nil {
				return err
			}
			data, err := rewriteJSONLAttachmentURLs(raw, srcReplyID, dstReplyID)
			if err != nil {
				return fmt.Errorf("rewrite %s: %w", name, err)
			}
			logLens[parts[0]] = int64(len(data))
			if err := writeMember(f.Name, data); err != nil {
				return err
			}
		case len(parts) == 3 && isWhiteboardTopicDir(parts[0]) && parts[1] == "panels" && strings.HasSuffix(parts[2], ".json"):
			raw, err := readMember(f)
			if err != nil {
				return err
			}
			data, err := rewriteJSONDocAttachmentURLs(raw, srcReplyID, dstReplyID)
			if err != nil {
				return fmt.Errorf("rewrite %s: %w", name, err)
			}
			if err := writeMember(f.Name, data); err != nil {
				return err
			}
		default:
			if err := copyArchiveMember(zw, f, limit, &total); err != nil {
				return err
			}
		}
	}

	if metaName != "" {
		updated, err := rewriteBoardMetaJSON(metaRaw, logLens)
		if err != nil {
			return fmt.Errorf("rewrite meta.json: %w", err)
		}
		if err := writeMember(metaName, updated); err != nil {
			return err
		}
	}
	return zw.Close()
}

// copyArchiveMember streams f unchanged into a new zw member, counting its
// inflated bytes against limit in *total.
func copyArchiveMember(zw *zip.Writer, f *zip.File, limit int64, total *int64) error {
	rc, err := f.Open()
	if err != nil {
		return fmt.Errorf("open archive member %s: %w", f.Name, err)
	}
	defer rc.Close()
	w, err := zw.Create(f.Name)
	if err != nil {
		return err
	}
	n, err := io.Copy(w, &io.LimitedReader{R: rc, N: limit - *total + 1})
	*total += n
	if err != nil {
		return fmt.Errorf("copy archive member %s: %w", f.Name, err)
	}
	if *total > limit {
		return fmt.Errorf("archive member %s: %w (%d bytes)", f.Name, errWhiteboardArchiveTooLarge, limit)
	}
	return nil
}

func isWhiteboardTopicDir(dir string) bool {
	if dir == whiteboardRevisionDir || !strings.HasPrefix(dir, "t") {
		return false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(dir, "t"))
	return err == nil && n > 0 && "t"+strconv.Itoa(n) == dir
}

func rewriteJSONLAttachmentURLs(data []byte, srcReplyID, dstReplyID string) ([]byte, error) {
	needle := []byte("/s/" + srcReplyID + "/attachment/")
	if !bytes.Contains(data, needle) {
		return data, nil
	}
	lines := bytes.Split(data, []byte{'\n'})
	var out bytes.Buffer
	out.Grow(len(data))
	changed := false
	for i, line := range lines {
		isTrailingEmpty := i == len(lines)-1 && len(line) == 0
		if isTrailingEmpty {
			break
		}
		if len(line) == 0 {
			out.WriteByte('\n')
			continue
		}
		rewritten, lineChanged, err := rewriteJSONObjectAttachmentURLs(line, srcReplyID, dstReplyID)
		if err != nil {
			return nil, err
		}
		if lineChanged {
			changed = true
		}
		out.Write(rewritten)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	if !changed {
		return data, nil
	}
	return out.Bytes(), nil
}

func rewriteJSONDocAttachmentURLs(data []byte, srcReplyID, dstReplyID string) ([]byte, error) {
	needle := []byte("/s/" + srcReplyID + "/attachment/")
	if !bytes.Contains(data, needle) {
		return data, nil
	}
	trailingNewline := bytes.HasSuffix(data, []byte{'\n'})
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return data, nil
	}
	rewritten, changed, err := rewriteJSONObjectAttachmentURLs(trimmed, srcReplyID, dstReplyID)
	if err != nil {
		return nil, err
	}
	if !changed {
		return data, nil
	}
	if trailingNewline {
		rewritten = append(rewritten, '\n')
	}
	return rewritten, nil
}

func rewriteJSONObjectAttachmentURLs(raw []byte, srcReplyID, dstReplyID string) ([]byte, bool, error) {
	needle := []byte("/s/" + srcReplyID + "/attachment/")
	if !bytes.Contains(raw, needle) {
		return raw, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false, err
	}
	rewrittenVal, changed := rewriteJSONValueAttachmentURLs(v, srcReplyID, dstReplyID)
	if !changed {
		return raw, false, nil
	}
	out, err := json.Marshal(rewrittenVal)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func rewriteJSONValueAttachmentURLs(v any, srcReplyID, dstReplyID string) (any, bool) {
	switch x := v.(type) {
	case string:
		next, changed := rewriteAttachmentURLsInString(x, srcReplyID, dstReplyID)
		return next, changed
	case []any:
		changed := false
		for i, elem := range x {
			next, c := rewriteJSONValueAttachmentURLs(elem, srcReplyID, dstReplyID)
			if c {
				x[i] = next
				changed = true
			}
		}
		return x, changed
	case map[string]any:
		changed := false
		for k, elem := range x {
			next, c := rewriteJSONValueAttachmentURLs(elem, srcReplyID, dstReplyID)
			if c {
				x[k] = next
				changed = true
			}
		}
		return x, changed
	default:
		return v, false
	}
}

// rewriteAttachmentURLsInString replaces every exact
// /s/<srcReplyID>/attachment/<name> occurrence in text with
// /s/<dstReplyID>/attachment/<name>. Prefixed paths (e.g. foo/s/...),
// extra trailing segments (/s/.../attachment/x.png/sub), traversal segments
// (..), and other sessions' reply-ids are left untouched.
func rewriteAttachmentURLsInString(text, srcReplyID, dstReplyID string) (string, bool) {
	needle := "/s/" + srcReplyID + "/attachment/"
	if !strings.Contains(text, needle) {
		return text, false
	}
	replacement := "/s/" + dstReplyID + "/attachment/"
	var b strings.Builder
	pos := 0
	changed := false
	for pos < len(text) {
		rel := strings.Index(text[pos:], needle)
		if rel < 0 {
			if changed {
				b.WriteString(text[pos:])
			}
			break
		}
		idx := pos + rel
		afterPrefix := idx + len(needle)
		if isAttachmentURLMatch(text, idx, afterPrefix) {
			if !changed {
				b.Grow(len(text))
				changed = true
			}
			b.WriteString(text[pos:idx])
			b.WriteString(replacement)
			pos = afterPrefix
			continue
		}
		if changed {
			b.WriteString(text[pos:afterPrefix])
		}
		pos = afterPrefix
	}
	if !changed {
		return text, false
	}
	return b.String(), true
}

func isAttachmentURLMatch(text string, start, afterPrefix int) bool {
	if start > 0 && isAttachmentLeftCont(text[start-1]) {
		return false
	}
	rest := text[afterPrefix:]
	nameLen := 0
	for nameLen < len(rest) && isAttachmentNameChar(rest[nameLen]) {
		nameLen++
	}
	if nameLen == 0 {
		return false
	}
	name := rest[:nameLen]
	if name == "." || name == ".." {
		return false
	}
	// Reject an extra path segment directly after <name> (e.g. x.png/sub).
	if nameLen < len(rest) && rest[nameLen] == '/' {
		return false
	}
	return true
}

func isAttachmentLeftCont(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
		ch == '_' || ch == '-' || ch == '.' || ch == '~' || ch == '/'
}

func isAttachmentNameChar(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
		ch == '.' || ch == '_' || ch == '-'
}

func rewriteBoardMetaJSON(data []byte, logLens map[string]int64) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	changed := false
	if rawState, ok := doc["state"]; ok && len(rawState) > 0 && string(rawState) != "null" {
		var state map[string]json.RawMessage
		if err := json.Unmarshal(rawState, &state); err != nil {
			return nil, err
		}
		stateChanged := false
		if _, has := state["metadata_revision"]; has {
			delete(state, "metadata_revision")
			stateChanged = true
		}
		if _, has := state["stale_nudge_revision"]; has {
			delete(state, "stale_nudge_revision")
			stateChanged = true
		}
		if stateChanged {
			b, err := json.Marshal(state)
			if err != nil {
				return nil, err
			}
			doc["state"] = b
			changed = true
		}
	}
	if rawTopics, ok := doc["topics"]; ok && len(rawTopics) > 0 && string(rawTopics) != "null" {
		var topics []map[string]json.RawMessage
		if err := json.Unmarshal(rawTopics, &topics); err != nil {
			return nil, err
		}
		topicsChanged := false
		for i := range topics {
			var dir string
			rawDir, ok := topics[i]["dir"]
			if !ok || json.Unmarshal(rawDir, &dir) != nil {
				continue
			}
			newLen, ok := logLens[dir]
			if !ok {
				continue
			}
			var oldLen int64
			rawLen, hasLen := topics[i]["log_bytes"]
			if !hasLen || json.Unmarshal(rawLen, &oldLen) != nil || oldLen != newLen {
				b, err := json.Marshal(newLen)
				if err != nil {
					return nil, err
				}
				topics[i]["log_bytes"] = b
				topicsChanged = true
			}
		}
		if topicsChanged {
			b, err := json.Marshal(topics)
			if err != nil {
				return nil, err
			}
			doc["topics"] = b
			changed = true
		}
	}
	if !changed {
		return data, nil
	}
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// CopyAttachments copies regular files from srcReplyID's inbox attachments
// directory into dstReplyID's attachments directory using O_EXCL creates
// without fsync. Symlinks, subdirectories, and irregular entries are skipped
// via Lstat without following them and logged. A missing source directory is
// a no-op.
func (s *SessionMigrationStores) CopyAttachments(ctx context.Context, srcReplyID, dstReplyID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	srcReplyID = strings.TrimSpace(srcReplyID)
	dstReplyID = strings.TrimSpace(dstReplyID)
	if !wsdashboard.ValidReplyID(srcReplyID) || !wsdashboard.ValidReplyID(dstReplyID) {
		return fmt.Errorf("copy attachments: valid source and destination reply-id are required")
	}
	if srcReplyID == dstReplyID {
		return fmt.Errorf("copy attachments: source and destination reply-id must differ")
	}

	srcDir := s.attachmentsDir(srcReplyID)
	srcInfo, err := os.Lstat(srcDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("copy attachments: stat source dir: %w", err)
	}
	if !srcInfo.IsDir() {
		s.logf("session migration: skipped non-directory attachments root %s (%s)", srcDir, srcInfo.Mode().Type())
		return nil
	}

	entries, err := os.ReadDir(srcDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("copy attachments: read source dir: %w", err)
	}

	dstDir := s.attachmentsDir(dstReplyID)
	dstCreated := false
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		srcPath := filepath.Join(srcDir, name)
		linfo, err := os.Lstat(srcPath)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("copy attachments: lstat %s: %w", name, err)
		}
		if !linfo.Mode().IsRegular() {
			s.logf("session migration: skipped non-regular attachment %q (%s)", name, linfo.Mode().Type())
			continue
		}

		srcFile, err := os.Open(srcPath)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("copy attachments: open %s: %w", name, err)
		}
		finfo, statErr := srcFile.Stat()
		if statErr != nil || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
			_ = srcFile.Close()
			s.logf("session migration: skipped changed non-regular attachment %q", name)
			continue
		}

		if stage := wsagent.CloneStageFromContext(ctx); stage != nil {
			err := stage.Write("attachment/"+name, func(w io.Writer) error {
				_, err := io.Copy(w, srcFile)
				return err
			})
			_ = srcFile.Close()
			if err != nil {
				return err
			}
			continue
		}
		if !dstCreated {
			if err := os.MkdirAll(dstDir, 0o755); err != nil {
				_ = srcFile.Close()
				return fmt.Errorf("copy attachments: create destination dir: %w", err)
			}
			dstCreated = true
		}

		dstPath := filepath.Join(dstDir, name)
		dstFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			_ = srcFile.Close()
			return fmt.Errorf("copy attachments: create %s: %w", name, err)
		}
		_, copyErr := io.Copy(dstFile, srcFile)
		closeDstErr := dstFile.Close()
		_ = srcFile.Close()
		if copyErr != nil || closeDstErr != nil {
			_ = os.Remove(dstPath)
			return fmt.Errorf("copy attachments: copy %s: %w", name, errors.Join(copyErr, closeDstErr))
		}
	}
	return nil
}

// CopyAgenda copies srcKey's agenda part (partAgenda) into dstKey under the
// session store's record lock and atomic-write discipline, keeping shared
// record caches and compaction summaries coherent so dstKey's first
// <ws-restore> sees it. A missing or empty source agenda is a no-op; todos,
// key identity, and whiteboard are never copied.
func (s *SessionMigrationStores) CopyAgenda(ctx context.Context, srcKey, dstKey string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	srcKey = strings.TrimSpace(srcKey)
	dstKey = strings.TrimSpace(dstKey)
	if !sessionKeyFilenamePattern.MatchString(srcKey) || !sessionKeyFilenamePattern.MatchString(dstKey) {
		return fmt.Errorf("copy agenda: valid source and destination session keys are required")
	}
	if srcKey == dstKey {
		return fmt.Errorf("copy agenda: source and destination session keys must differ")
	}

	d, err := s.sessions.dirs()
	if err != nil {
		return err
	}

	var (
		record  sessionRecord
		loadErr error
	)
	func() {
		unlock := s.sessions.lockSessionKey(d, srcKey)
		defer unlock()
		record, loadErr = s.sessions.loadRecordWithBoard(d, srcKey, partAgenda, nil, nil)
	}()

	var srcAgenda map[string]json.RawMessage
	switch {
	case loadErr == nil:
		srcAgenda = record.Agenda
	case errors.Is(loadErr, errSessionNotFound):
		// A missing source key or agenda is a no-op.
		return nil
	default:
		return fmt.Errorf("copy agenda: load source %s: %w", srcKey, loadErr)
	}

	if len(srcAgenda) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if stage := wsagent.CloneStageFromContext(ctx); stage != nil {
		return stage.Write("agenda", func(w io.Writer) error { return json.NewEncoder(w).Encode(srcAgenda) })
	}
	cloned := make(map[string]json.RawMessage, len(srcAgenda))
	for k, v := range srcAgenda {
		cloned[k] = append(json.RawMessage(nil), v...)
	}

	return s.sessions.mutateRecord(dstKey, partAgenda, func(dst *sessionRecord) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		dst.Agenda = cloned
		return nil
	})
}

// TransferMail moves pending mail with a durable receipt for forward sweeps.
func (s *SessionMigrationStores) TransferMail(ctx context.Context, opID, srcReplyID, dstReplyID string, claimed []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.mailbox.TransferMail(opID, srcReplyID, dstReplyID, claimed)
}

// MailReceiptIDs lets startup find completed transfers whose final
// receipt deletion was interrupted.
func (s *SessionMigrationStores) MailReceiptIDs(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.mailbox == nil || s.mailbox.server == nil {
		return nil, fmt.Errorf("list mail receipts: mailbox is not configured")
	}
	return s.mailbox.server.mailboxPaths().Store().MigrationReceiptIDs()
}

// ClearMailReceipt releases the replay guard once recovery is complete.
func (s *SessionMigrationStores) ClearMailReceipt(ctx context.Context, opID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.mailbox == nil || s.mailbox.server == nil {
		return fmt.Errorf("clear mail receipt: mailbox is not configured")
	}
	err := s.mailbox.server.mailboxPaths().Store().ClearMigrationReceipt(opID)
	if err == nil && s.mailbox.wake != nil {
		s.mailbox.wake.Wake()
	}
	return moveMailError(err)
}

// TransferMail parses the source record outside the store lock and wakes
// the mailbox only after a nonempty transfer commits.
func (m *LeadMailbox) TransferMail(opID, srcReplyID, dstReplyID string, claimed []string) error {
	if m == nil || m.server == nil {
		return fmt.Errorf("transfer mail: mailbox is not configured")
	}
	srcReplyID = strings.TrimSpace(srcReplyID)
	dstReplyID = strings.TrimSpace(dstReplyID)
	if !wsdashboard.ValidReplyID(srcReplyID) || !wsdashboard.ValidReplyID(dstReplyID) {
		return fmt.Errorf("transfer mail: valid source and destination reply-id are required")
	}
	if srcReplyID == dstReplyID {
		return fmt.Errorf("transfer mail: source and destination reply-id must differ")
	}

	parsed := make([]wsmailbox.Envelope, 0, len(claimed))
	for _, text := range claimed {
		parsed = append(parsed, parseMailText(text))
	}

	store := m.server.mailboxPaths().Store()
	moved, err := store.TransferMigrationMail(opID, srcReplyID, dstReplyID, parsed)
	if err != nil {
		return moveMailError(err)
	}
	if moved && m.wake != nil {
		m.wake.Wake()
	}
	return nil
}

// DiscardDestination removes only the copies this type creates for dst:
// closes/evicts any held board slot and removes dst's board directory, removes
// dst's attachments directory, and removes sessions/<dst.WSKey>/agenda.json.
// Never touches the source.
func (s *SessionMigrationStores) DiscardDestination(ctx context.Context, dst wsagent.MigrationSessionRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var errs []error

	if replyID := strings.TrimSpace(dst.ReplyID); replyID != "" && wsdashboard.ValidReplyID(replyID) {
		if s.boards != nil {
			if err := s.boards.evictAndRemoveDir(s.boards.boardDirForReplyID(replyID)); err != nil {
				errs = append(errs, fmt.Errorf("discard destination board: %w", err))
			}
		} else if s.dashboardDir != "" {
			if err := os.RemoveAll(whiteboardBoardDir(s.dashboardDir, replyID)); err != nil {
				errs = append(errs, fmt.Errorf("discard destination board: %w", err))
			}
		}
		if s.dashboardDir != "" {
			if err := os.RemoveAll(s.attachmentsDir(replyID)); err != nil {
				errs = append(errs, fmt.Errorf("discard destination attachments: %w", err))
			}
		}
	}

	if key := strings.TrimSpace(dst.WSKey); key != "" && sessionKeyFilenamePattern.MatchString(key) {
		if err := s.discardAgenda(key); err != nil {
			errs = append(errs, fmt.Errorf("discard destination agenda: %w", err))
		}
	}

	return errors.Join(errs...)
}

func (s *SessionMigrationStores) discardAgenda(key string) error {
	d, err := s.sessions.dirs()
	if err != nil {
		return err
	}
	unlock := s.sessions.lockSessionKey(d, key)
	defer unlock()
	rec, err := s.sessions.loadRecordWithBoard(d, key, partAgenda, nil, nil)
	if errors.Is(err, errSessionNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(rec.Agenda) == 0 {
		return nil
	}
	return s.writeAgendaLocked(d, key, &rec, nil)
}

// writeAgendaLocked persists one agenda part while the caller holds the key
// lock, refreshing any primed compaction summary after the SQL commit.
func (s *SessionMigrationStores) writeAgendaLocked(d sessionDirs, key string, rec *sessionRecord, agenda map[string]json.RawMessage) error {
	prev := rec.Agenda
	rec.Agenda = agenda
	if err := s.sessions.writeParts(d, key, rec, partAgenda); err != nil {
		rec.Agenda = prev
		return err
	}
	s.sessions.cacheCompactionSummary(d, key, *rec, partAgenda, partAgenda)
	return nil
}

// evictAndRemoveDir closes any held BoardDB for dir under its slot admission
// lock, clears related-agent index entries, removes dir from disk, releases
// the empty slot, and notifies onLoadArchive to drop cached mockup bundles.
func (s *WhiteboardStores) evictAndRemoveDir(dir string) error {
	if dir == "" {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return os.RemoveAll(dir)
	}
	slot := s.slots[dir]
	if slot == nil {
		slot = new(whiteboardSlot)
		s.slots[dir] = slot
	}
	slot.users++
	if slot.timer != nil {
		slot.timer.Stop()
	}
	s.mu.Unlock()

	slot.mu.Lock()
	closeErr := slot.close()
	s.mu.Lock()
	for id := range s.agentRelations[dir] {
		delete(s.agentBoards[id], dir)
		if len(s.agentBoards[id]) == 0 {
			delete(s.agentBoards, id)
		}
	}
	delete(s.agentRelations, dir)
	onLoad := s.onLoadArchive
	s.mu.Unlock()

	removeErr := os.RemoveAll(dir)
	s.release(dir, slot, false)
	slot.mu.Unlock()

	if onLoad != nil {
		onLoad(dir)
	}
	return errors.Join(closeErr, removeErr)
}
