package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Pinned to 521dce3afc session_auth.go, without comments. Never alias the
// current type here. A field added to key.json would be lost on a downgrade.
type preExecutorSessionKey struct {
	SchemaVersion         int               `json:"schema_version"`
	Root                  string            `json:"root"`
	Scope                 string            `json:"scope"`
	Parent                string            `json:"parent,omitempty"`
	Overrides             map[string]string `json:"overrides,omitempty"`
	Note                  string            `json:"note,omitempty"`
	ReviewTrackNudgeShown bool              `json:"review_track_nudge_shown,omitempty"`
	MailboxReplyOpened    bool              `json:"mailbox_reply_opened,omitempty"`
	Harness               string            `json:"harness,omitempty"`
	HarnessSession        string            `json:"harness_session,omitempty"`
	HarnessCwd            string            `json:"harness_cwd,omitempty"`
	CompanionRole         string            `json:"companion_role,omitempty"`
}

// The key-only path through 521dce3afc session_layout.go writeParts.
// partKey was never empty, so it always took the atomic replacement branch.
// There is no shared reader cache between the two simulated processes.
func editPreExecutorSessionKey(t *testing.T, s *sessionStore, d sessionDirs, key, parent string) {
	t.Helper()
	var raw []byte
	if err := s.withSessionDB(d, func(db *sessionDB) error {
		var err error
		raw, _, err = db.readIdentityColumn(key)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var record preExecutorSessionKey
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	if record.Parent != parent || record.Scope != string(roleLead) || record.Overrides["review_phase"] != "lite" {
		t.Fatal("previous reader lost the role, lineage or session override")
	}
	record.Overrides["review_phase"] = "full"
	payload, err := json.Marshal(&record)
	if err != nil {
		t.Fatal(err)
	}
	sessionTestExec(t, s, key, `UPDATE sessions SET identity = ? WHERE key = ?`, payload, key)
}

func TestWhiteboardExecuteSessionReopen(t *testing.T) {
	f := newExecuteFixture(t)
	call := f.execute(t, context.Background(), executeArgs())
	w := f.worker(t, call)
	mcpResearchText(t, w.update("plan", executeCommands), false)
	w.proc.reply(`{"plan":"done"}`)
	if got := executeResult(t, call.await(t), false); got.Status != "completed" {
		t.Fatal(got)
	}
	d, err := w.sessions.dirs()
	if err != nil {
		t.Fatal(err)
	}
	for key, parent := range map[string]string{f.key: "", w.key: f.key} {
		if err := w.sessions.setOverride(key, "review_phase", "lite"); err != nil {
			t.Fatal(err)
		}
		editPreExecutorSessionKey(t, w.sessions, d, key, parent)
	}
	// A fresh connection has neither cached identity nor a pending request.
	reopened := f.connect(t, w.id, w.spec.WSMCP.Env, false)
	for _, key := range []string{f.key, w.key} {
		if value, ok := reopened.sessions.getOverride(key, "review_phase"); !ok || value != "full" {
			t.Fatal("new reader missed previous writer's edit")
		}
	}
	query := executeRPC(context.Background(), reopened, "whiteboard.query", map[string]any{"session_key": w.key, "panel": "p1"})
	if text := mcpResearchText(t, query, false); !strings.Contains(text, "Plan") {
		t.Fatal(text)
	}
	if len(w.proc.sent()) != 1 || len(f.backend.snapshot()) != 1 {
		t.Fatal("reopen replayed work")
	}
	f.checkDelivery(t, w, 0)
}
