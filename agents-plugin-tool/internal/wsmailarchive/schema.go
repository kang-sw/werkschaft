package wsmailarchive

// SchemaVersion is the mail_archive_meta schema_version this binary writes.
// Open adopts a version-1 database and refuses anything newer or foreign
// before running any DDL (see store.go).
const SchemaVersion = 1

const metaKeySchemaVersion = "schema_version"

// archiveTableNames lists every user table this package owns. Safe adoption
// uses it to recognise a foreign SQLite database: a database carrying user
// tables but no mail_archive_meta is not a mail archive and is refused
// untouched.
var archiveTableNames = []string{
	"mail_archive_meta",
	"mail_archive_messages",
	"mail_archive_fts",
	"mail_blobs",
	"mail_blob_chunks",
	"mail_message_blobs",
	"mail_drafts",
	"mail_draft_blobs",
	"mail_backfill_state",
}

// archiveIndexNames and archiveTriggerNames complete the required-object
// inventory a pre-existing file must carry (together with archiveTableNames)
// to be adopted as a valid version-1 archive. Existence probes against these
// bounded name lists are the whole validation: no row scans, no
// integrity_check on open.
var archiveIndexNames = []string{
	"idx_mail_arch_folder_sort",
	"idx_mail_arch_folder_sort_text",
	"idx_mail_arch_folder_role",
	"idx_mail_arch_thread",
	"idx_mail_arch_server_state_sort",
	"idx_mail_message_blobs_sha256",
	"idx_mail_drafts_scope",
	"idx_mail_draft_blobs_sha256",
}

var archiveTriggerNames = []string{
	"mail_archive_fts_ai",
	"mail_archive_fts_ad",
	"mail_archive_fts_au",
}

// ftsAfterUpdateTrigger reindexes only when an FTS-bearing column's value
// actually changes: server-state-only transitions (deleted_on_server,
// star/unread) and identical replays assign the indexed columns with equal
// values, and SQLite fires UPDATE OF triggers on assignment alone, so the
// WHEN guard compares old/new per column (IS NOT is the null-safe
// inequality) to skip the delete+insert FTS cycle per row.
const ftsAfterUpdateTrigger = `CREATE TRIGGER IF NOT EXISTS mail_archive_fts_au AFTER UPDATE OF subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names ON mail_archive_messages
		WHEN old.subject IS NOT new.subject
			OR old.sender_name IS NOT new.sender_name
			OR old.sender_email IS NOT new.sender_email
			OR old.recipients_text IS NOT new.recipients_text
			OR old.plain_fallback IS NOT new.plain_fallback
			OR old.attachment_names IS NOT new.attachment_names
		BEGIN
		INSERT INTO mail_archive_fts(mail_archive_fts, rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
		VALUES ('delete', old.rowid, old.subject, old.sender_name, old.sender_email, old.recipients_text, old.plain_fallback, old.attachment_names);
		INSERT INTO mail_archive_fts(rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
		VALUES (new.rowid, new.subject, new.sender_name, new.sender_email, new.recipients_text, new.plain_fallback, new.attachment_names);
	END`

// archiveSchema runs in order inside one transaction on open. The messages
// layout is the ticket literal schema with one addition: sort_key stays the
// literal INTEGER (parity with the chat cursor ordering) while sort_key_text
// carries the exact cursor text, which an INTEGER cannot represent losslessly
// for every chat cursor. Writers MUST populate sort_key_text with the exact
// cursor string alongside sort_key; readers that need exact chat cursor
// fidelity order by sort_key_text.
//
// mail_blob_chunks gains ON UPDATE CASCADE (beyond the ticket sketch) so the
// streaming writer can publish chunks under a provisional key and rename the
// blob row to its computed SHA-256 inside the same transaction; message and
// draft references are only inserted after the final hash is known.
var archiveSchema = []string{
	`CREATE TABLE IF NOT EXISTS mail_archive_meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS mail_archive_messages (
		rowid                 INTEGER PRIMARY KEY AUTOINCREMENT,
		plugin_id             TEXT NOT NULL,
		workspace_ext_id      TEXT NOT NULL,
		ext_msg_id            TEXT NOT NULL,
		folder_ext_id         TEXT NOT NULL,
		folder_role           TEXT NOT NULL DEFAULT '',
		thread_root_id        TEXT NOT NULL DEFAULT '',
		in_reply_to           TEXT NOT NULL DEFAULT '',
		sort_key              INTEGER NOT NULL,
		sort_key_text         TEXT NOT NULL DEFAULT '',
		sent_at               TEXT NOT NULL,
		sender_ext_id         TEXT NOT NULL DEFAULT '',
		sender_name           TEXT NOT NULL DEFAULT '',
		sender_email          TEXT NOT NULL DEFAULT '',
		subject               TEXT NOT NULL DEFAULT '',
		recipients_text       TEXT NOT NULL DEFAULT '',
		plain_fallback        TEXT NOT NULL DEFAULT '',
		text_md               TEXT NOT NULL DEFAULT '',
		body_html_sanitized   TEXT NOT NULL DEFAULT '',
		blocked_images_json   TEXT NOT NULL DEFAULT '[]',
		mail_meta_json        TEXT NOT NULL DEFAULT '{}',
		attachments_json      TEXT NOT NULL DEFAULT '[]',
		attachment_names      TEXT NOT NULL DEFAULT '',
		has_attachments       INTEGER NOT NULL DEFAULT 0,
		size_bytes            INTEGER NOT NULL DEFAULT 0,
		is_starred            INTEGER NOT NULL DEFAULT 0,
		is_unread             INTEGER NOT NULL DEFAULT 0,
		server_state          TEXT NOT NULL DEFAULT 'live' CHECK (server_state IN ('live', 'deleted_on_server')),
		server_deleted_at     TEXT NOT NULL DEFAULT '',
		archived_at           TEXT NOT NULL,
		updated_at            TEXT NOT NULL,
		UNIQUE(plugin_id, workspace_ext_id, ext_msg_id)
	)`,
	`CREATE INDEX IF NOT EXISTS idx_mail_arch_folder_sort
		ON mail_archive_messages(plugin_id, workspace_ext_id, folder_ext_id, sort_key DESC, ext_msg_id DESC)`,
	`CREATE INDEX IF NOT EXISTS idx_mail_arch_folder_sort_text
		ON mail_archive_messages(plugin_id, workspace_ext_id, folder_ext_id, sort_key_text DESC, ext_msg_id DESC)`,
	// Covering scope+folder+role index for SetFolderRole's range seeks:
	// folder_role < ? and folder_role > ? each seek straight to the first
	// differing-role entry in index order, so an unchanged folder role is
	// two probes instead of a scan of the folder's retained history.
	`CREATE INDEX IF NOT EXISTS idx_mail_arch_folder_role
		ON mail_archive_messages(plugin_id, workspace_ext_id, folder_ext_id, folder_role, rowid)`,
	`CREATE INDEX IF NOT EXISTS idx_mail_arch_thread
		ON mail_archive_messages(plugin_id, workspace_ext_id, thread_root_id, sort_key ASC)`,
	`CREATE INDEX IF NOT EXISTS idx_mail_arch_server_state_sort
		ON mail_archive_messages(plugin_id, workspace_ext_id, server_state, sort_key ASC)`,
	// Scope+rowid index for Trim's keyset batch scan: without it the planner
	// walks the (plugin, workspace, ext_msg_id) autoindex and sorts the
	// remaining matches through a TEMP B-TREE on every page. Deliberately not
	// in archiveIndexNames: adoption of a pre-existing v1 archive runs no DDL
	// (see migrate), so requiring it would refuse archives written before it
	// existed; on those the planner simply falls back to the old plan.
	`CREATE INDEX IF NOT EXISTS idx_mail_arch_scope_rowid
		ON mail_archive_messages(plugin_id, workspace_ext_id, rowid, ext_msg_id)`,
	`CREATE VIRTUAL TABLE IF NOT EXISTS mail_archive_fts USING fts5(
		subject,
		sender_name,
		sender_email,
		recipients_text,
		plain_fallback,
		attachment_names,
		content='mail_archive_messages',
		content_rowid='rowid',
		tokenize='unicode61'
	)`,
	`CREATE TRIGGER IF NOT EXISTS mail_archive_fts_ai AFTER INSERT ON mail_archive_messages BEGIN
		INSERT INTO mail_archive_fts(rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
		VALUES (new.rowid, new.subject, new.sender_name, new.sender_email, new.recipients_text, new.plain_fallback, new.attachment_names);
	END`,
	`CREATE TRIGGER IF NOT EXISTS mail_archive_fts_ad AFTER DELETE ON mail_archive_messages BEGIN
		INSERT INTO mail_archive_fts(mail_archive_fts, rowid, subject, sender_name, sender_email, recipients_text, plain_fallback, attachment_names)
		VALUES ('delete', old.rowid, old.subject, old.sender_name, old.sender_email, old.recipients_text, old.plain_fallback, old.attachment_names);
	END`,
	ftsAfterUpdateTrigger,
	`CREATE TABLE IF NOT EXISTS mail_blobs (
		sha256       TEXT PRIMARY KEY,
		size_bytes   INTEGER NOT NULL,
		chunk_count  INTEGER NOT NULL,
		mime         TEXT NOT NULL DEFAULT 'application/octet-stream',
		created_at   TEXT NOT NULL
	)`,
	`CREATE TABLE IF NOT EXISTS mail_blob_chunks (
		sha256    TEXT NOT NULL REFERENCES mail_blobs(sha256) ON DELETE CASCADE ON UPDATE CASCADE,
		chunk_no  INTEGER NOT NULL,
		data      BLOB NOT NULL,
		PRIMARY KEY(sha256, chunk_no)
	) WITHOUT ROWID`,
	`CREATE TABLE IF NOT EXISTS mail_message_blobs (
		plugin_id        TEXT NOT NULL,
		workspace_ext_id TEXT NOT NULL,
		ext_msg_id       TEXT NOT NULL,
		sha256           TEXT NOT NULL REFERENCES mail_blobs(sha256),
		PRIMARY KEY(plugin_id, workspace_ext_id, ext_msg_id, sha256)
	) WITHOUT ROWID`,
	`CREATE INDEX IF NOT EXISTS idx_mail_message_blobs_sha256
		ON mail_message_blobs(sha256, plugin_id, workspace_ext_id, ext_msg_id)`,
	`CREATE TABLE IF NOT EXISTS mail_drafts (
		draft_id              TEXT PRIMARY KEY,
		plugin_id             TEXT NOT NULL,
		workspace_ext_id      TEXT NOT NULL,
		revision              INTEGER NOT NULL DEFAULT 1,
		origin                TEXT NOT NULL CHECK (origin IN ('human', 'ai')),
		ai_linked_session_key TEXT NOT NULL DEFAULT '',
		tab_open              INTEGER NOT NULL DEFAULT 1,
		has_notice_dot        INTEGER NOT NULL DEFAULT 0,
		reply_thread_id       TEXT NOT NULL DEFAULT '',
		in_reply_to           TEXT NOT NULL DEFAULT '',
		to_json               TEXT NOT NULL DEFAULT '[]',
		cc_json               TEXT NOT NULL DEFAULT '[]',
		bcc_json              TEXT NOT NULL DEFAULT '[]',
		subject               TEXT NOT NULL DEFAULT '',
		body                  TEXT NOT NULL DEFAULT '',
		attachments_json      TEXT NOT NULL DEFAULT '[]',
		pending_ai_diff_json  TEXT NOT NULL DEFAULT '',
		undo_stack_json       TEXT NOT NULL DEFAULT '[]',
		created_at            TEXT NOT NULL,
		updated_at            TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS idx_mail_drafts_scope
		ON mail_drafts(plugin_id, workspace_ext_id, tab_open, updated_at DESC)`,
	`CREATE TABLE IF NOT EXISTS mail_draft_blobs (
		draft_id TEXT NOT NULL REFERENCES mail_drafts(draft_id) ON DELETE CASCADE,
		sha256   TEXT NOT NULL REFERENCES mail_blobs(sha256),
		PRIMARY KEY(draft_id, sha256)
	) WITHOUT ROWID`,
	`CREATE INDEX IF NOT EXISTS idx_mail_draft_blobs_sha256
		ON mail_draft_blobs(sha256, draft_id)`,
	`CREATE TABLE IF NOT EXISTS mail_backfill_state (
		plugin_id        TEXT NOT NULL,
		workspace_ext_id TEXT NOT NULL,
		folder_ext_id    TEXT NOT NULL,
		oldest_cursor    TEXT NOT NULL DEFAULT '',
		status           TEXT NOT NULL DEFAULT 'idle' CHECK (status IN ('idle', 'running', 'paused', 'completed', 'error')),
		fetched_count    INTEGER NOT NULL DEFAULT 0,
		last_error       TEXT NOT NULL DEFAULT '',
		updated_at       TEXT NOT NULL,
		PRIMARY KEY(plugin_id, workspace_ext_id, folder_ext_id)
	) WITHOUT ROWID`,
}
