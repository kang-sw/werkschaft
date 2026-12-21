package mockadapter

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
)

// Stateful lv4-chat-mail demo mailbox. The wire names and payload shapes
// mirror the host mail protocol (mail/* optional RPCs, mail_meta records,
// mailarchive:<sha256> streamed attachment references); this package is a
// standalone peer, so it cannot import the host service package.
//
// State transitions are the source of truth after the initial seed: every
// successful triage mutation pushes the destination record (plus a source
// tombstone for folder changes) through cache/upsert before replying, and
// sync/start|now never replays the seed snapshot. A message therefore
// cannot resurrect in its old folder after a move or delete, and repeating
// sync emits no further deltas.

const (
	methodMailMarkRead     = "mail/mark_read"
	methodMailStar         = "mail/star"
	methodMailMove         = "mail/move"
	methodMailDelete       = "mail/delete"
	methodMailSpam         = "mail/spam"
	methodMailFolderCreate = "mail/folder_create"
	methodMailFolderEmpty  = "mail/folder_empty"
)

const (
	mailFolderInbox   = "mock-inbox"
	mailFolderSent    = "mock-sent"
	mailFolderDrafts  = "mock-drafts"
	mailFolderTrash   = "mock-trash"
	mailFolderOther   = "mock-other"
	mailFolderArchive = "mock-archive"
	mailFolderJunk    = "mock-junk"
	mailFolderProject = "mock-proj-atlas"

	colleagueUserID = "mock-colleague"

	smallReportRef = "mock:mail-report"
	smallOlderRef  = "mock:mail-older-note"
	largeRef       = "mock:mail-large"
)

// Mirrors the host MailActionParams wire shape field for field.
type mailActionWire struct {
	WorkspaceID       string   `json:"workspace_id"`
	FolderExtID       string   `json:"folder_ext_id,omitempty"`
	ExtMsgIDs         []string `json:"ext_msg_ids,omitempty"`
	Unread            *bool    `json:"unread,omitempty"`
	Starred           *bool    `json:"starred,omitempty"`
	TargetFolderExtID string   `json:"target_folder_ext_id,omitempty"`
	Permanent         *bool    `json:"permanent,omitempty"`
	IsSpam            *bool    `json:"is_spam,omitempty"`
	Name              string   `json:"name,omitempty"`
	ParentExtID       string   `json:"parent_ext_id,omitempty"`
}

type mailFolderState struct {
	ID     string
	Role   string
	Name   string
	Parent string
}

type mailAttachmentState struct {
	Filename       string
	MIME           string
	SizeBytes      int64
	ExtRef         string // lazy legacy ref (small payloads) or external URL
	BlobID         string // legacy payload staged via blob path (archive hosts pre-upsert, or a host fetch echo); exposed as blob:<id>
	SHA256         string // streamed payloads committed to the mail archive
	ExternalLink   bool
	URL            string
	RequiresStream bool // regular payload only a mail_archive_stream host can carry
}

type mailMessageState struct {
	ID           string
	FolderID     string
	TS           int64
	Seq          int64
	SenderID     string
	Text         string
	Subject      string
	To           []string
	CC           []string
	BCC          []string
	InReplyTo    string
	References   []string
	ThreadRootID string
	BodyHTML     string
	IsUnread     bool
	IsStarred    bool
	Attachments  []mailAttachmentState

	Delivered   bool // an upsert record for the current state reached the host
	PendingEcho bool // streamed send committed locally, not yet echoed by the adapter
	HistoryOnly bool // older pool delivered only through history/fetch
	Deleted     bool // permanently removed on the server; tombstone already pushed
	LegacyExact bool // mock-mail-1 seed record must stay byte-identical until mutated
}

func (m *mailMessageState) requiresStream() bool {
	for _, a := range m.Attachments {
		if a.RequiresStream {
			return true
		}
	}
	return false
}

type mailState struct {
	folders        []*mailFolderState
	folderByID     map[string]*mailFolderState
	msgs           []*mailMessageState
	byID           map[string]*mailMessageState
	nextCustomFold int
}

func mockSmallMailAttachmentBytes(seed int64) []byte {
	return []byte(fmt.Sprintf("Q3 operations report (seed %d)\nRevenue, retention, and launch readiness summaries for the quarter.\n", seed))
}

func mockOlderMailAttachmentBytes(seed int64) []byte {
	return []byte(fmt.Sprintf("Prior week notes (seed %d)\nStatus snapshot carried over from the previous week.\n", seed))
}

func newMailState(baseTS, seed int64) *mailState {
	s := &mailState{folderByID: map[string]*mailFolderState{}, byID: map[string]*mailMessageState{}, nextCustomFold: 1}
	for _, f := range []mailFolderState{
		{ID: mailFolderInbox, Role: "inbox", Name: "Mail inbox"},
		{ID: mailFolderSent, Role: "sent", Name: "Mail sent"},
		{ID: mailFolderDrafts, Role: "drafts", Name: "Mail drafts"},
		{ID: mailFolderTrash, Role: "trash", Name: "Mail trash"},
		{ID: mailFolderOther, Role: "", Name: "Mail "},
		{ID: mailFolderArchive, Role: "archive", Name: "Archive"},
		{ID: mailFolderJunk, Role: "junk", Name: "Junk"},
		{ID: mailFolderProject, Role: "", Name: "Project Atlas"},
		{ID: "mock-proj-atlas-briefs", Role: "", Name: "Project Atlas Briefs", Parent: mailFolderProject},
	} {
		folder := f
		s.folders = append(s.folders, &folder)
		s.folderByID[folder.ID] = &folder
	}
	mk := func(m mailMessageState) {
		msg := m
		s.msgs = append(s.msgs, &msg)
		s.byID[msg.ID] = &msg
	}
	atlasRoot := "mock-mail-atlas-1"
	// mock-mail-1 keeps its original seed record exactly (see LegacyExact);
	// the remaining fields describe the same message once it is mutated.
	mk(mailMessageState{ID: "mock-mail-1", FolderID: mailFolderInbox, TS: baseTS, SenderID: UserID,
		Text: "Mock mail body", Subject: "Mock mail subject", To: []string{"reader@example.invalid"}, LegacyExact: true})
	mk(mailMessageState{ID: atlasRoot, FolderID: mailFolderInbox, TS: baseTS + 1000, Seq: 2, SenderID: colleagueUserID,
		Subject: "Atlas launch — timeline and owners", To: []string{"reader@example.invalid"}, CC: []string{"ops@example.invalid"},
		ThreadRootID: atlasRoot, IsUnread: true,
		Text:     "The Atlas launch timeline is ready for review. Owners and milestones are confirmed for the next two sprints.",
		BodyHTML: `<p>Hi all,</p><p>The Atlas launch timeline is ready for review.</p><img src="https://cdn.example.invalid/atlas/launch-chart.png" alt="Launch chart"><p><a href="https://example.invalid/atlas/plan">Open the launch plan</a></p><script>alert("demo")</script>`})
	mk(mailMessageState{ID: "mock-mail-atlas-2", FolderID: mailFolderInbox, TS: baseTS + 2000, Seq: 3, SenderID: UserID,
		Subject: "Re: Atlas launch — timeline and owners", To: []string{"riley.chen@example.invalid"},
		ThreadRootID: atlasRoot, InReplyTo: atlasRoot, References: []string{atlasRoot}, IsUnread: true,
		Text: "Confirmed from the services side. The integration freeze lands at the end of next week."})
	mk(mailMessageState{ID: "mock-mail-atlas-3", FolderID: mailFolderInbox, TS: baseTS + 3000, Seq: 4, SenderID: colleagueUserID,
		Subject: "Re: Atlas launch — timeline and owners", To: []string{"reader@example.invalid"},
		ThreadRootID: atlasRoot, InReplyTo: "mock-mail-atlas-2", References: []string{atlasRoot, "mock-mail-atlas-2"}, IsStarred: true,
		Text: "Added the launch owners to the plan. Flagging this thread as the reference for the weekly sync."})
	mk(mailMessageState{ID: "mock-mail-report", FolderID: mailFolderInbox, TS: baseTS + 4000, Seq: 5, SenderID: colleagueUserID,
		Subject: "Q3 operations report", To: []string{"reader@example.invalid"}, IsUnread: true,
		Text: "Q3 operations report attached — revenue, retention, and launch readiness in one document.",
		Attachments: []mailAttachmentState{{Filename: "q3-operations-report.txt", MIME: "text/plain",
			SizeBytes: int64(len(mockSmallMailAttachmentBytes(seed))), ExtRef: smallReportRef}}})
	mk(mailMessageState{ID: "mock-mail-large", FolderID: mailFolderInbox, TS: baseTS + 5000, Seq: 6, SenderID: UserID,
		Subject: "Board pack — large scan", To: []string{"reader@example.invalid"}, IsUnread: true,
		Text: "Board pack scan attached. The file is too large for the legacy blob path and travels through the mail archive stream.",
		Attachments: []mailAttachmentState{{Filename: "board-pack-scan.bin", MIME: "application/octet-stream",
			SizeBytes: largeMailAttachmentSize, ExtRef: largeRef, RequiresStream: true}}})
	mk(mailMessageState{ID: "mock-mail-sharelink", FolderID: mailFolderInbox, TS: baseTS + 6000, Seq: 7, SenderID: colleagueUserID,
		Subject: "Atlas launch recording", To: []string{"reader@example.invalid"},
		Text: "Recording of the launch walkthrough is shared at the link below; nothing was attached.",
		Attachments: []mailAttachmentState{{Filename: "launch-recording.mp4", MIME: "video/mp4", SizeBytes: 734003200,
			ExtRef: "https://files.example.invalid/atlas/launch-recording.mp4", ExternalLink: true,
			URL: "https://files.example.invalid/atlas/launch-recording.mp4"}}})
	mk(mailMessageState{ID: "mock-mail-sent-1", FolderID: mailFolderSent, TS: baseTS + 7000, Seq: 8, SenderID: UserID,
		Subject: "Re: Atlas launch — timeline and owners", To: []string{"riley.chen@example.invalid"},
		ThreadRootID: atlasRoot, InReplyTo: "mock-mail-atlas-3", References: []string{atlasRoot, "mock-mail-atlas-2", "mock-mail-atlas-3"},
		Text: "Sent the confirmed timeline to the launch owners."})
	mk(mailMessageState{ID: "mock-mail-draft-1", FolderID: mailFolderDrafts, TS: baseTS + 8000, Seq: 9, SenderID: UserID,
		Subject: "Atlas announcement draft", To: []string{"reader@example.invalid"},
		Text: "Draft announcement for the Atlas launch; not sent yet."})
	mk(mailMessageState{ID: "mock-mail-archive-1", FolderID: mailFolderArchive, TS: baseTS + 9000, Seq: 10, SenderID: colleagueUserID,
		Subject: "FY24 audit confirmation", To: []string{"reader@example.invalid"},
		Text: "Archived confirmation for the FY24 audit file."})
	mk(mailMessageState{ID: "mock-mail-junk-1", FolderID: mailFolderJunk, TS: baseTS + 10000, Seq: 11, SenderID: "mock-alerts",
		Subject: "Unusual sign-in alert", To: []string{"reader@example.invalid"},
		Text: "A sign-in attempt was reported for this mailbox and routed to Junk."})
	mk(mailMessageState{ID: "mock-mail-project-1", FolderID: mailFolderProject, TS: baseTS + 11000, Seq: 12, SenderID: colleagueUserID,
		Subject: "Atlas risks and mitigations", To: []string{"reader@example.invalid"}, IsStarred: true,
		Text: "Risk register for Project Atlas: rollout timing, data migration, and support coverage."})
	mk(mailMessageState{ID: "mock-mail-trash-1", FolderID: mailFolderTrash, TS: baseTS + 12000, Seq: 13, SenderID: UserID,
		Subject: "Obsolete launch checklist", To: []string{"reader@example.invalid"},
		Text: "Superseded launch checklist kept in Trash."})
	// Older pool, delivered only through history/fetch backfill.
	mk(mailMessageState{ID: "mock-mail-old-1", FolderID: mailFolderInbox, TS: baseTS - 100000, Seq: 14, SenderID: colleagueUserID,
		HistoryOnly: true, Subject: "Prior week status", To: []string{"reader@example.invalid"},
		Text: "Status snapshot from the prior week, available through backfill."})
	mk(mailMessageState{ID: "mock-mail-old-2", FolderID: mailFolderInbox, TS: baseTS - 200000, Seq: 15, SenderID: UserID,
		HistoryOnly: true, Subject: "Prior week notes", To: []string{"reader@example.invalid"},
		Text: "Notes from the prior week attached.",
		Attachments: []mailAttachmentState{{Filename: "prior-week-notes.txt", MIME: "text/plain",
			SizeBytes: int64(len(mockOlderMailAttachmentBytes(seed))), ExtRef: smallOlderRef}}})
	mk(mailMessageState{ID: "mock-mail-old-sent-1", FolderID: mailFolderSent, TS: baseTS - 150000, Seq: 16, SenderID: UserID,
		HistoryOnly: true, Subject: "Prior week update sent", To: []string{"riley.chen@example.invalid"},
		Text: "Update sent to the launch owners in the prior week."})
	mk(mailMessageState{ID: "mock-mail-old-project-1", FolderID: mailFolderProject, TS: baseTS - 120000, Seq: 17, SenderID: colleagueUserID,
		HistoryOnly: true, Subject: "Atlas kickoff notes", To: []string{"reader@example.invalid"},
		Text: "Kickoff notes for Project Atlas from the prior week."})
	return s
}

func (s *mailState) folder(id string) *mailFolderState { return s.folderByID[id] }

func (s *mailState) folderByRole(role string) *mailFolderState {
	for _, f := range s.folders {
		if f.Role == role {
			return f
		}
	}
	return nil
}

func (p *peer) hostHasStream() bool {
	for _, c := range p.hostCaps {
		if c == wsext.CapabilityMailArchiveStream {
			return true
		}
	}
	return false
}

func folderRecord(f *mailFolderState) wsext.CacheUpsertRecord {
	data := object{"kind": "mail_folder", "display_name": f.Name, "folder_role": f.Role}
	if f.Parent != "" {
		data["parent_ext_id"] = f.Parent
	}
	return record("chat.conversation", convKey(f.ID), data)
}

func mailAttachmentObject(a mailAttachmentState) object {
	out := object{"filename": a.Filename, "mime": a.MIME, "size_bytes": a.SizeBytes}
	switch {
	case a.ExternalLink:
		out["ext_ref"] = a.URL
		out["external_link"] = true
		out["url"] = a.URL
	case a.SHA256 != "":
		// Streamed archive payload: the scoped owner SHA is the identity.
		// Never emit a blob_id (empty or otherwise) for these.
		out["ext_ref"] = "mailarchive:" + a.SHA256
		out["sha256"] = a.SHA256
	case a.BlobID != "":
		out["ext_ref"] = "blob:" + a.BlobID
		out["blob_id"] = a.BlobID
	default:
		out["ext_ref"] = a.ExtRef
	}
	return out
}

func mailMessageData(m *mailMessageState) object {
	if m.LegacyExact {
		return object{"ts_ms": m.TS, "text_md": "Mock mail body",
			"mail_meta": object{"subject": "Mock mail subject", "to": []string{"reader@example.invalid"}}}
	}
	data := object{"ts_ms": m.TS, "seq": m.Seq, "msg_kind": "user", "sender_ext_id": m.SenderID, "text_md": m.Text}
	if m.ThreadRootID != "" {
		data["thread_root_id"] = m.ThreadRootID
	}
	if m.InReplyTo != "" {
		data["reply_to_ext_msg_id"] = m.InReplyTo
	}
	if len(m.Attachments) > 0 {
		atts := make([]any, 0, len(m.Attachments))
		for _, a := range m.Attachments {
			atts = append(atts, mailAttachmentObject(a))
		}
		data["attachments"] = atts
	}
	meta := object{"subject": m.Subject, "is_starred": m.IsStarred, "is_unread": m.IsUnread}
	if len(m.To) > 0 {
		meta["to"] = m.To
	}
	if len(m.CC) > 0 {
		meta["cc"] = m.CC
	}
	if len(m.BCC) > 0 {
		meta["bcc"] = m.BCC
	}
	if m.InReplyTo != "" {
		meta["in_reply_to"] = m.InReplyTo
	}
	if len(m.References) > 0 {
		meta["references"] = m.References
	}
	if m.ThreadRootID != "" {
		meta["reply_thread_id"] = m.ThreadRootID
	}
	if m.BodyHTML != "" {
		meta["body_html"] = m.BodyHTML
	}
	data["mail_meta"] = meta
	return data
}

func mailMessageRecord(m *mailMessageState) wsext.CacheUpsertRecord {
	return record("chat.message", msgKey(m.FolderID, m.ID), mailMessageData(m))
}

func mailTombstoneRecord(folderID, extMsgID string) wsext.CacheUpsertRecord {
	return wsext.CacheUpsertRecord{Type: "chat.message", Key: msgKey(folderID, extMsgID), Tombstone: true}
}

func mailInvalid(message string) error {
	return &wsext.RPCError{Code: -32602, Message: message}
}

func mailMethodToken(method string) (string, bool) {
	switch method {
	case methodMailMarkRead, methodMailStar, methodMailMove, methodMailDelete, methodMailSpam:
		return "mail_triage", true
	case methodMailFolderCreate, methodMailFolderEmpty:
		return "mail_folders", true
	}
	return "", false
}

// pushMailDelta upserts records and, only on host acknowledgement, marks the
// touched messages delivered under their new state.
func (p *peer) pushMailDelta(records []wsext.CacheUpsertRecord, touched []*mailMessageState) error {
	if len(records) == 0 {
		return nil
	}
	if err := p.upsert(records...); err != nil {
		return err
	}
	for _, m := range touched {
		m.Delivered = true
		m.PendingEcho = false
		m.LegacyExact = false
	}
	return nil
}

func (s *mailState) backup(ids []string) map[string]mailMessageState {
	out := make(map[string]mailMessageState, len(ids))
	for _, id := range ids {
		if m := s.byID[id]; m != nil {
			out[id] = *m
		}
	}
	return out
}

func (s *mailState) restore(backup map[string]mailMessageState) {
	for id, saved := range backup {
		if m := s.byID[id]; m != nil {
			*m = saved
		}
	}
}

func (p *peer) mailRPC(method string, raw json.RawMessage) (any, error) {
	token, known := mailMethodToken(method)
	if !known {
		return nil, &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "method not found"}
	}
	if !p.has("mail") || !p.has(token) {
		return nil, &wsext.RPCError{Code: wsext.JSONRPCMethodNotFound, Message: "unsupported capability " + token}
	}
	if !p.authenticated {
		return nil, domainError("AUTH_EXPIRED")
	}
	var params mailActionWire
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, &wsext.RPCError{Code: -32602, Message: "invalid params"}
		}
	}
	if !p.seeded {
		if err := p.seed(); err != nil {
			return nil, err
		}
	}
	if p.mail == nil {
		p.mail = newMailState(p.timestamp(), p.opts.Seed)
	}
	st := p.mail

	switch method {
	case methodMailFolderCreate:
		if strings.TrimSpace(params.Name) == "" {
			return nil, mailInvalid("name is required for mail/folder_create")
		}
		if params.ParentExtID != "" && st.folder(params.ParentExtID) == nil {
			return nil, mailInvalid("unknown parent_ext_id")
		}
		folder := &mailFolderState{ID: fmt.Sprintf("mock-custom-%d", st.nextCustomFold), Role: "", Name: params.Name, Parent: params.ParentExtID}
		st.nextCustomFold++
		st.folders = append(st.folders, folder)
		st.folderByID[folder.ID] = folder
		if err := p.upsert(folderRecord(folder)); err != nil {
			st.folders = st.folders[:len(st.folders)-1]
			delete(st.folderByID, folder.ID)
			return nil, err
		}
		return object{"folder_ext_id": folder.ID}, nil
	case methodMailFolderEmpty:
		folder := st.folder(params.FolderExtID)
		if folder == nil {
			return nil, mailInvalid("unknown folder_ext_id")
		}
		if folder.Role != "trash" && folder.Role != "junk" {
			return nil, mailInvalid("mail/folder_empty is restricted to trash or junk folders")
		}
		var affected []*mailMessageState
		var ids []string
		var records []wsext.CacheUpsertRecord
		for _, m := range st.msgs {
			if m.FolderID == folder.ID && !m.Deleted && !(m.requiresStream() && !p.hostHasStream()) {
				affected = append(affected, m)
				ids = append(ids, m.ID)
				records = append(records, mailTombstoneRecord(folder.ID, m.ID))
			}
		}
		backup := st.backup(ids)
		for _, m := range affected {
			m.Deleted = true
		}
		if err := p.pushMailDelta(records, affected); err != nil {
			st.restore(backup)
			return nil, err
		}
		return object{}, nil
	}

	// Bulk message actions.
	ids, err := dedupeMailIDs(params.ExtMsgIDs)
	if err != nil {
		return nil, err
	}
	resolveDest := func(target, role string, required bool) (string, error) {
		if target != "" {
			if st.folder(target) == nil {
				return "", mailInvalid(fmt.Sprintf("unknown target folder %q", target))
			}
			return target, nil
		}
		if !required {
			if f := st.folderByRole(role); f != nil {
				return f.ID, nil
			}
		}
		if required {
			return "", mailInvalid("target_folder_ext_id is required")
		}
		return "", mailInvalid("no " + role + " folder in scope")
	}

	var dest string
	switch method {
	case methodMailMove:
		dest, err = resolveDest(params.TargetFolderExtID, "", true)
	case methodMailDelete:
		if params.Permanent == nil {
			return nil, mailInvalid("permanent is required for mail/delete")
		}
		if !*params.Permanent {
			dest, err = resolveDest(params.TargetFolderExtID, "trash", false)
		}
	case methodMailSpam:
		if params.IsSpam == nil {
			return nil, mailInvalid("is_spam is required for mail/spam")
		}
		if *params.IsSpam {
			dest, err = resolveDest(params.TargetFolderExtID, "junk", false)
		} else {
			dest, err = resolveDest(params.TargetFolderExtID, "inbox", false)
		}
	case methodMailMarkRead:
		if params.Unread == nil {
			return nil, mailInvalid("unread is required for mail/mark_read")
		}
	case methodMailStar:
		if params.Starred == nil {
			return nil, mailInvalid("starred is required for mail/star")
		}
	}
	if err != nil {
		return nil, err
	}

	// Stage regular payloads before the first upsert that carries them
	// (a not-yet-delivered history-only message can be triaged before
	// any backfill). Already-staged payloads keep their BlobID and are
	// not re-staged; permanent deletes only tombstone, so they need no
	// staging. A staging failure aborts before any state mutation.
	if !(method == methodMailDelete && *params.Permanent) {
		var stage []*mailMessageState
		for _, id := range ids {
			m := st.byID[id]
			if m == nil || m.Deleted {
				continue
			}
			if m.requiresStream() && !p.hostHasStream() && !m.Delivered && !m.PendingEcho {
				continue
			}
			stage = append(stage, m)
		}
		if err := p.stageRegularMailAttachments(stage...); err != nil {
			return nil, err
		}
	}

	backup := st.backup(ids)
	var affected []*mailMessageState
	var records []wsext.CacheUpsertRecord
	seen := map[string]bool{}
	for _, id := range ids {
		m := st.byID[id]
		if m == nil || m.Deleted || seen[id] {
			continue
		}
		if m.requiresStream() && !p.hostHasStream() && !m.Delivered && !m.PendingEcho {
			continue
		}
		seen[id] = true
		affected = append(affected, m)
		m.LegacyExact = false
		switch method {
		case methodMailMarkRead:
			m.IsUnread = *params.Unread
			records = append(records, mailMessageRecord(m))
		case methodMailStar:
			m.IsStarred = *params.Starred
			records = append(records, mailMessageRecord(m))
		case methodMailDelete:
			if *params.Permanent {
				m.Deleted = true
				records = append(records, mailTombstoneRecord(m.FolderID, m.ID))
			} else {
				src := m.FolderID
				m.FolderID = dest
				records = append(records, mailMessageRecord(m))
				if src != dest {
					records = append(records, mailTombstoneRecord(src, m.ID))
				}
			}
		case methodMailMove, methodMailSpam:
			src := m.FolderID
			m.FolderID = dest
			records = append(records, mailMessageRecord(m))
			if src != dest {
				records = append(records, mailTombstoneRecord(src, m.ID))
			}
		}
	}
	if err := p.pushMailDelta(records, affected); err != nil {
		st.restore(backup)
		return nil, err
	}
	if dest != "" && method != methodMailDelete {
		return object{"folder_ext_id": dest}, nil
	}
	if dest != "" && method == methodMailDelete && params.Permanent != nil && !*params.Permanent {
		return object{"folder_ext_id": dest}, nil
	}
	return object{}, nil
}

func dedupeMailIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, mailInvalid("ext_msg_ids is required")
	}
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			return nil, mailInvalid("ext_msg_ids must be non-blank")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// mailHistory serves stateful mail backfill for one folder. Older pages walk
// the not-yet-delivered pool newest-first; a "newer" page first echoes
// streamed sends committed locally without an immediate upsert. Delivered
// pages are marked, so a repeated fetch never replays them, and deleted or
// moved-away messages are filtered by current state at fetch time.
func (p *peer) mailHistory(m object) (any, error) {
	conv := str(m, "conversation_ext_id")
	cursor := str(m, "cursor")
	direction := str(m, "direction")
	limit := 50
	if v, ok := m["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	if limit > 200 {
		limit = 200
	}
	st := p.mail
	deliverable := func(msg *mailMessageState) bool {
		if msg.Deleted || msg.Delivered {
			return false
		}
		if msg.requiresStream() && !p.hostHasStream() {
			return false
		}
		return true
	}
	var candidates []*mailMessageState
	var nextCursor any
	if direction == "newer" {
		for _, msg := range st.msgs {
			if msg.FolderID == conv && msg.PendingEcho && !msg.Deleted {
				candidates = append(candidates, msg)
			}
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].TS != candidates[j].TS {
				return candidates[i].TS < candidates[j].TS
			}
			return candidates[i].ID < candidates[j].ID
		})
		// Keyset cursor (ts:id of the last echoed message), like the
		// older direction: an offset into the PendingEcho set would
		// skip messages because each delivered page shrinks that set.
		if cursor != "" {
			parts := strings.SplitN(cursor, ":", 3)
			if len(parts) != 3 || parts[0] != "mockhistnew1" {
				return nil, mailInvalid("invalid history cursor")
			}
			cts, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return nil, mailInvalid("invalid history cursor")
			}
			cid := parts[2]
			filtered := candidates[:0]
			for _, msg := range candidates {
				if msg.TS > cts || (msg.TS == cts && msg.ID > cid) {
					filtered = append(filtered, msg)
				}
			}
			candidates = filtered
		}
		page := candidates
		if len(page) > limit {
			page = page[:limit]
		}
		if len(page) > 0 && len(page) < len(candidates) {
			last := page[len(page)-1]
			nextCursor = fmt.Sprintf("mockhistnew1:%d:%s", last.TS, last.ID)
		}
		candidates = page
	} else {
		for _, msg := range st.msgs {
			if msg.FolderID == conv && !msg.PendingEcho && deliverable(msg) {
				candidates = append(candidates, msg)
			}
		}
		sort.Slice(candidates, func(i, j int) bool {
			if candidates[i].TS != candidates[j].TS {
				return candidates[i].TS > candidates[j].TS
			}
			return candidates[i].ID > candidates[j].ID
		})
		if cursor != "" {
			parts := strings.SplitN(cursor, ":", 3)
			if len(parts) != 3 || parts[0] != "mockhist1" {
				return nil, mailInvalid("invalid history cursor")
			}
			cts, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return nil, mailInvalid("invalid history cursor")
			}
			cid := parts[2]
			filtered := candidates[:0]
			for _, msg := range candidates {
				if msg.TS < cts || (msg.TS == cts && msg.ID < cid) {
					filtered = append(filtered, msg)
				}
			}
			candidates = filtered
		}
		page := candidates
		if len(page) > limit {
			page = page[:limit]
		}
		if len(page) > 0 && len(page) < len(candidates) {
			last := page[len(page)-1]
			nextCursor = fmt.Sprintf("mockhist1:%d:%s", last.TS, last.ID)
		}
		candidates = page
	}
	// Regular payloads are staged before the upsert that first carries
	// them on archive-enabled hosts; a staging failure returns before
	// any delivery marking, so a retry re-fetches the same page.
	if err := p.stageRegularMailAttachments(candidates...); err != nil {
		return nil, err
	}
	records := make([]wsext.CacheUpsertRecord, 0, len(candidates))
	for _, msg := range candidates {
		msg.LegacyExact = false
		records = append(records, mailMessageRecord(msg))
	}
	if err := p.pushMailDelta(records, candidates); err != nil {
		return nil, err
	}
	return object{"next_cursor": nextCursor, "fetched": len(candidates)}, nil
}

// isKnownMailFolderID reports whether conv is one of the seeded demo
// mail folders. Custom folders (triage-created or send-created) live in
// mail state and are found through folder() instead.
func isKnownMailFolderID(conv string) bool {
	switch conv {
	case mailFolderInbox, mailFolderSent, mailFolderDrafts, mailFolderTrash,
		mailFolderOther, mailFolderArchive, mailFolderJunk, mailFolderProject,
		"mock-proj-atlas-briefs":
		return true
	}
	return false
}

// applySendMailMeta copies the mail_meta fields of a msg/send request
// into demo state. Streamed and ordinary sends share it so a sent
// record echoed later by triage/history carries the same headers the
// immediate upsert carried.
func applySendMailMeta(msg *mailMessageState, m object) {
	meta, ok := m["mail_meta"].(map[string]any)
	if !ok {
		return
	}
	msg.Subject = str(meta, "subject")
	msg.To = mailMetaStringList(meta, "to")
	msg.CC = mailMetaStringList(meta, "cc")
	msg.BCC = mailMetaStringList(meta, "bcc")
	if v := str(meta, "in_reply_to"); v != "" {
		msg.InReplyTo = v
	}
	msg.References = mailMetaStringList(meta, "references")
	msg.BodyHTML = str(meta, "body_html")
	if v, ok := meta["is_starred"].(bool); ok {
		msg.IsStarred = v
	}
	if v, ok := meta["is_unread"].(bool); ok {
		msg.IsUnread = v
	}
	if msg.ThreadRootID == "" {
		msg.ThreadRootID = str(meta, "reply_thread_id")
	}
}

func mailMetaStringList(m object, key string) []string {
	arr, ok := m[key].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}
