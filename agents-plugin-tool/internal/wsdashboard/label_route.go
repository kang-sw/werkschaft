package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

// The session display label: a name the user gives one session on the
// dashboard, shown in place of its reply-id in the session page's head, its
// tab title, the session rail, and the index list. It is display only: the
// reply-id stays the session's address, URL, and mailbox id everywhere else.
//
// The label lives in the session's registry directory (SessionDir) as
// labelFileName, written only by POST /s/<reply-id>/label {"label"}. The
// route takes the board-answer write routes' gate (a POST carrying the
// daemon's own Origin, for a session the index holds) and needs no live
// adapter, so an ended session can be renamed too. An empty label removes
// the file, which shows the reply-id again. The index reads the file on each
// re-read of the session (Session.Label), so a change raises the session's
// revision and every page's head and rail re-render through their streams.
// A missing or unreadable file is no label; an older daemon that does not
// know the file leaves it alone, and the registry prunes it with the
// session's directory.

const (
	// labelFileName is the label's file in a session directory.
	labelFileName = "label.json"
	// maxLabelRunes bounds a label's length, in characters.
	maxLabelRunes = 64
	// labelBodyLimit bounds the label route's body.
	labelBodyLimit = 4 << 10
)

// labelRecord is the label file's content. Readers ignore unknown fields.
type labelRecord struct {
	Label string `json:"label"`
}

// errLabelTooLong and errLabelControl are cleanLabel's refusals.
var (
	errLabelTooLong = fmt.Errorf("a label holds at most %d characters", maxLabelRunes)
	errLabelControl = errors.New("a label is one line of text: no line breaks or control characters")
)

// cleanLabel trims raw and checks it is a label: valid UTF-8, one line
// without control characters, and at most maxLabelRunes characters. An empty
// result means no label.
func cleanLabel(raw string) (string, error) {
	label := strings.TrimSpace(raw)
	if !utf8.ValidString(label) {
		return "", errLabelControl
	}
	for _, r := range label {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return "", errLabelControl
		}
	}
	if utf8.RuneCountInString(label) > maxLabelRunes {
		return "", errLabelTooLong
	}
	return label, nil
}

// readSessionLabel reads the label in the session directory sessionDir; a
// missing, unreadable, or invalid file reads as no label.
func readSessionLabel(sessionDir string) string {
	raw, err := os.ReadFile(filepath.Join(sessionDir, labelFileName))
	if err != nil {
		return ""
	}
	var rec labelRecord
	if json.Unmarshal(raw, &rec) != nil {
		return ""
	}
	label, err := cleanLabel(rec.Label)
	if err != nil {
		return ""
	}
	return label
}

// writeSessionLabel replaces the label in sessionDir atomically, or removes
// it when label is empty. label is already clean (cleanLabel).
func writeSessionLabel(sessionDir, label string) error {
	if label == "" {
		err := os.Remove(filepath.Join(sessionDir, labelFileName))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	raw, err := json.Marshal(labelRecord{Label: label})
	if err != nil {
		return err
	}
	return writePrivateFile(sessionDir, labelFileName, append(raw, '\n'))
}

// loadLabelsFromMeta seeds the in-memory label map from the startup SQLite
// snapshot so session reads stay memory-only after cutover (2000).
func (d *Daemon) loadLabelsFromMeta(snap *wsmeta.Snapshot) {
	d.labelMu.Lock()
	defer d.labelMu.Unlock()
	d.labels = map[string]string{}
	if snap == nil {
		return
	}
	for replyID, raw := range snap.Labels {
		if label, err := cleanLabel(raw); err == nil && label != "" {
			d.labels[replyID] = label
		}
	}
}

// sessionLabel returns replyID's display label from memory when SQLite-backed,
// or from label.json in legacy fallback.
func (d *Daemon) sessionLabel(replyID string) string {
	if d.meta != nil {
		d.labelMu.RLock()
		label := d.labels[replyID]
		d.labelMu.RUnlock()
		return label
	}
	return readSessionLabel(SessionDir(d.dir, replyID))
}

// setSessionLabel persists replyID's already-clean label and updates the
// in-memory cache when SQLite-backed.
func (d *Daemon) setSessionLabel(replyID, label string) error {
	if d.meta != nil {
		d.labelMu.Lock()
		defer d.labelMu.Unlock()
		if err := d.meta.SetLabel(context.Background(), replyID, label); err != nil {
			return err
		}
		if d.labels == nil {
			d.labels = map[string]string{}
		}
		// Retain explicit clears in RAM so ambient identity cannot resurrect
		// the runner's original label before the next index refresh.
		d.labels[replyID] = label
		return nil
	}
	if err := writeSessionLabel(SessionDir(d.dir, replyID), label); err != nil {
		return err
	}
	d.labelMu.Lock()
	if d.labels == nil {
		d.labels = map[string]string{}
	}
	d.labels[replyID] = label
	d.labelMu.Unlock()
	return nil
}

// saveSessionLabel persists replyID's label and publishes it to the existing
// indexed row before returning. Holding the session's lane across the write
// and publish keeps a concurrent re-read from landing an older label after
// this one; a removed row is not recreated. The change hook runs without the
// index mutex.
func (d *Daemon) saveSessionLabel(replyID, label string) error {
	x := d.index
	x.lanesMu.Lock()
	l := x.hold(replyID)
	x.lanesMu.Unlock()
	defer func() {
		x.lanesMu.Lock()
		x.unhold(replyID, l)
		x.lanesMu.Unlock()
	}()
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := d.setSessionLabel(replyID, label); err != nil {
		return err
	}
	changed := false
	x.mu.Lock()
	if entry := x.sessions[replyID]; entry != nil && entry.session.Label != label {
		next := entry.session
		next.Label = label
		next.Rev++
		x.setSessionLocked(entry, next)
		changed = true
	}
	x.mu.Unlock()
	if changed && x.opts.OnChange != nil {
		x.opts.OnChange(replyID)
	}
	return nil
}

// handleSessionLabel serves POST /s/<reply-id>/label: it sets or clears the
// session's display label and answers {"label"}, the label as stored.
func (d *Daemon) handleSessionLabel(w http.ResponseWriter, r *http.Request, replyID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !sameOrigin(r) {
		http.Error(w, "cross-origin request refused", http.StatusForbidden)
		return
	}
	if d.index == nil || !ValidReplyID(replyID) {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	if _, ok := d.index.Session(replyID); !ok {
		http.Error(w, "unknown session", http.StatusNotFound)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, labelBodyLimit))
	if err != nil {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	var req labelRecord
	if err := json.Unmarshal(raw, &req); err != nil {
		http.Error(w, "malformed request body", http.StatusBadRequest)
		return
	}
	label, err := NewSessionLabel(req.Label)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := d.saveSessionLabel(replyID, label); err != nil {
		fmt.Fprintf(d.log, "dashboard: write label %s: %v\n", replyID, err)
		http.Error(w, "the label could not be saved", http.StatusInternalServerError)
		return
	}
	// The label is already published; the scheduled re-read still refreshes
	// the session's other state without blocking the response.
	d.index.Reread(replyID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, labelRecord{Label: label})
}
