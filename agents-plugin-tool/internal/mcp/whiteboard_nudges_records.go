package mcp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const nudgeRosterReplyBatchSize = 128

type discoveredSessionLead struct {
	key      string
	identity []byte
}

func isLeadNudgeIdentity(r sessionRecord, root string) bool {
	return r.Scope == string(roleLead) && r.Parent == "" && r.Root == root && filepath.IsAbs(r.Root)
}

func (n *WhiteboardNudges) readIdentityRecord(key string) (sessionRecord, error) {
	var rec sessionRecord
	err := n.records.withSessionDB(n.dirs(), func(db *sessionDB) error {
		var rerr error
		rec, rerr = db.readParts(key, partKey, nil)
		return rerr
	})
	return rec, err
}

// initialIdentity reads pre-lock identity evidence from sessions.db via the
// shared handle (hitting the coherent identity cache when bound).
func (n *WhiteboardNudges) initialIdentity(t nudgeTarget) (sessionRecord, bool) {
	return n.identity(t)
}

func (n *WhiteboardNudges) pokedRecord(t nudgeTarget) (nudgeKeyIdentity, bool) {
	r, err := n.readIdentityRecord(t.key)
	if err != nil {
		return nudgeKeyIdentity{}, false
	}
	return nudgeKeyIdentity{Root: r.Root, Scope: r.Scope, Parent: r.Parent}, true
}

// sessionDBNeedsCreateSkip prevents unbound discovery on an absent cache root
// from creating empty cache directories or sessions.db files.
func (n *WhiteboardNudges) sessionDBNeedsCreateSkip(d sessionDirs) (bool, error) {
	if r := n.records; r != nil {
		r.mu.Lock()
		boundOrClosing := r.sessionBound || r.sessionClosed || r.bindCh != nil
		r.mu.Unlock()
		if boundOrClosing {
			return false, nil
		}
	}
	root, err := canonicalSessionDirsRoot(d)
	if err != nil {
		return false, err
	}
	_, err = wsstate.Stat(filepath.Join(root, sessionDBName))
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	return false, err
}

func scanDiscoveredSessionLeads(rows *sql.Rows) ([]discoveredSessionLead, error) {
	var out []discoveredSessionLead
	for rows.Next() {
		var item discoveredSessionLead
		if err := rows.Scan(&item.key, &item.identity); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, item)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return out, nil
}

func parseLeadNudgeIdentity(row discoveredSessionLead) (nudgeKeyIdentity, bool) {
	if !sessionKeyFilenamePattern.MatchString(row.key) {
		return nudgeKeyIdentity{}, false
	}
	keyRec, err := parseSessionIdentity(row.identity)
	if err != nil {
		return nudgeKeyIdentity{}, false
	}
	if keyRec.Scope != string(roleLead) || keyRec.Parent != "" {
		return nudgeKeyIdentity{}, false
	}
	return nudgeKeyIdentity{
		Root:   keyRec.Root,
		Scope:  keyRec.Scope,
		Parent: keyRec.Parent,
	}, true
}

func discoverSessionLeads(db *sessionDB) ([]discoveredSessionLead, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}

	rows, err := db.db.QueryContext(
		context.Background(),
		`SELECT key, identity FROM sessions WHERE scope = ? AND parent = ''`,
		string(roleLead),
	)
	if err != nil {
		return nil, err
	}
	return scanDiscoveredSessionLeads(rows)
}

func discoverSessionLeadsByReplyIDs(db *sessionDB, replyIDs []string) ([]discoveredSessionLead, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	if len(replyIDs) == 0 {
		return nil, nil
	}
	ctx := context.Background()
	var out []discoveredSessionLead
	for start := 0; start < len(replyIDs); start += nudgeRosterReplyBatchSize {
		end := min(start+nudgeRosterReplyBatchSize, len(replyIDs))
		batch, err := querySessionLeadsByReplyIDBatch(ctx, db, replyIDs[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, batch...)
	}
	return out, nil
}

func querySessionLeadsByReplyIDBatch(ctx context.Context, db *sessionDB, replyIDs []string) ([]discoveredSessionLead, error) {
	placeholders := strings.Repeat("?,", len(replyIDs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(replyIDs)+1)
	for _, id := range replyIDs {
		args = append(args, id)
	}
	args = append(args, string(roleLead))
	// Force sessions_reply so SQLite never falls back to sessions_scope and scans historical leads.
	query := `SELECT key, identity FROM sessions INDEXED BY sessions_reply WHERE reply_id IN (` + placeholders + `) AND scope = ? AND parent = ''`
	rows, err := db.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanDiscoveredSessionLeads(rows)
}

func (n *WhiteboardNudges) snapshotRosterReplyIDs(pending map[nudgeTarget]bool) []string {
	var memberIDs []string
	if n.rosterMemberIDs != nil {
		memberIDs = n.rosterMemberIDs()
	}
	seen := make(map[string]struct{}, len(memberIDs)+len(pending))
	out := make([]string, 0, len(memberIDs)+len(pending))
	add := func(id string) {
		if strings.TrimSpace(id) == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range memberIDs {
		add(id)
	}
	for t := range pending {
		if sessionKeyFilenamePattern.MatchString(t.key) {
			add(wsmailbox.ReplyID(t.key))
		}
	}
	sort.Strings(out)
	return out
}

func (n *WhiteboardNudges) refreshReplyCollisionEvidence(targetKey, replyID string) bool {
	if strings.TrimSpace(replyID) == "" {
		return false
	}
	var rows []discoveredSessionLead
	if err := n.records.withSessionDB(n.dirs(), func(db *sessionDB) error {
		var qerr error
		rows, qerr = discoverSessionLeadsByReplyIDs(db, []string{replyID})
		return qerr
	}); err != nil {
		fmt.Fprintf(n.log, "whiteboard nudges: discovery: %v\n", err)
		return false
	}
	for key := range n.known {
		if key != targetKey && wsmailbox.ReplyID(key) == replyID {
			delete(n.known, key)
		}
	}
	for _, row := range rows {
		if row.key == targetKey {
			continue
		}
		if id, ok := parseLeadNudgeIdentity(row); ok {
			n.known[row.key] = id
		}
	}
	return true
}

func (n *WhiteboardNudges) discoverSessionRecords(pending map[nudgeTarget]bool) map[nudgeTarget]time.Time {
	d := n.dirs()
	n.known = map[string]nudgeKeyIdentity{}

	var replyIDs []string
	rostered := n.rosterMemberIDs != nil
	if rostered {
		replyIDs = n.snapshotRosterReplyIDs(pending)
		if len(replyIDs) == 0 {
			return map[nudgeTarget]time.Time{}
		}
	}

	skip, err := n.sessionDBNeedsCreateSkip(d)
	if err != nil {
		fmt.Fprintf(n.log, "whiteboard nudges: discovery: %v\n", err)
		return map[nudgeTarget]time.Time{}
	}
	if skip {
		return map[nudgeTarget]time.Time{}
	}

	var rows []discoveredSessionLead
	if err := n.records.withSessionDB(d, func(db *sessionDB) error {
		var qerr error
		if rostered {
			rows, qerr = discoverSessionLeadsByReplyIDs(db, replyIDs)
		} else {
			rows, qerr = discoverSessionLeads(db)
		}
		return qerr
	}); err != nil {
		fmt.Fprintf(n.log, "whiteboard nudges: discovery: %v\n", err)
		return map[nudgeTarget]time.Time{}
	}

	out := map[nudgeTarget]time.Time{}
	associations := map[string]int{}
	for _, row := range rows {
		id, ok := parseLeadNudgeIdentity(row)
		if !ok {
			continue
		}
		n.known[row.key] = id
		if !filepath.IsAbs(id.Root) {
			continue
		}
		associations[wsmailbox.ReplyID(row.key)]++
		out[nudgeTarget{row.key, id.Root}] = time.Time{}
	}
	nudgeSuppressCollisions(out, associations)
	return out
}
