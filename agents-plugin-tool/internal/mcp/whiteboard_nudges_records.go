package mcp

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsstate"
)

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

func (n *WhiteboardNudges) pokedRecord(t nudgeTarget) (nudgeKeyIdentity, *nudgeIdentity, bool) {
	r, err := n.readIdentityRecord(t.key)
	if err != nil {
		return nudgeKeyIdentity{}, nil, false
	}
	return nudgeKeyIdentity{Root: r.Root, Scope: r.Scope, Parent: r.Parent}, nil, true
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

func discoverSessionLeads(db *sessionDB) ([]discoveredSessionLead, error) {
	if db == nil || db.db == nil {
		return nil, errSessionDBClosed
	}
	db.mu.Lock()
	defer db.mu.Unlock()

	rows, err := db.db.QueryContext(
		context.Background(),
		`SELECT key, identity FROM sessions WHERE scope = ? AND parent = ''`,
		string(roleLead),
	)
	if err != nil {
		return nil, err
	}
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

func (n *WhiteboardNudges) discoverSessionRecords() map[nudgeTarget]time.Time {
	d := n.dirs()
	n.identities = map[string]nudgeIdentity{}
	n.known = map[string]nudgeKeyIdentity{}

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
		rows, qerr = discoverSessionLeads(db)
		return qerr
	}); err != nil {
		fmt.Fprintf(n.log, "whiteboard nudges: discovery: %v\n", err)
		return map[nudgeTarget]time.Time{}
	}

	out := map[nudgeTarget]time.Time{}
	associations := map[string]int{}
	for _, row := range rows {
		if !sessionKeyFilenamePattern.MatchString(row.key) {
			continue
		}
		keyRec, err := parseSessionIdentity(row.identity)
		if err != nil {
			continue
		}
		if keyRec.Scope != string(roleLead) || keyRec.Parent != "" {
			continue
		}
		n.known[row.key] = nudgeKeyIdentity{
			Root:   keyRec.Root,
			Scope:  keyRec.Scope,
			Parent: keyRec.Parent,
		}
		if !filepath.IsAbs(keyRec.Root) {
			continue
		}
		associations[wsmailbox.ReplyID(row.key)]++
		out[nudgeTarget{row.key, keyRec.Root}] = time.Time{}
	}
	nudgeSuppressCollisions(out, associations)
	return out
}
