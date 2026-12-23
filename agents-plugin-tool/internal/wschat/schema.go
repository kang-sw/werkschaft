package wschat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// projectionDDL is additive Type 4 structured history in the held extension cache.
// It deliberately leaves meta.schema_version unchanged for older readers.
const projectionDDL = `CREATE TABLE IF NOT EXISTS chat_workspaces (
    plugin_id        TEXT NOT NULL,
    workspace_ext_id TEXT NOT NULL,
    display_name     TEXT NOT NULL DEFAULT '',
    icon_ext_ref     TEXT NOT NULL DEFAULT '',
    icon_blob_id     TEXT NOT NULL DEFAULT '',
    raw_meta_json    TEXT NOT NULL DEFAULT '',
    tombstone        INTEGER NOT NULL DEFAULT 0,
    updated_at_ms    INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id)
);

CREATE TABLE IF NOT EXISTS chat_conversations (
    plugin_id            TEXT NOT NULL,
    workspace_ext_id     TEXT NOT NULL,
    conversation_ext_id  TEXT NOT NULL,
    kind                 TEXT NOT NULL,
    display_name         TEXT NOT NULL DEFAULT '',
    parent_ext_id        TEXT NOT NULL DEFAULT '',
    folder_role          TEXT NOT NULL DEFAULT '', -- inbox | sent | drafts | trash | archive | junk | ''
    topic                TEXT NOT NULL DEFAULT '',
    is_archived          INTEGER NOT NULL DEFAULT 0,
    is_muted             INTEGER NOT NULL DEFAULT 0,
    is_pinned            INTEGER NOT NULL DEFAULT 0,
    last_activity_ts_ms  INTEGER NOT NULL DEFAULT 0,
    last_read_ext_msg_id TEXT NOT NULL DEFAULT '',
    last_read_ts_ms      INTEGER NOT NULL DEFAULT 0,
    unread_count         INTEGER NOT NULL DEFAULT 0,
    unread_mention_count INTEGER NOT NULL DEFAULT 0,
    member_count         INTEGER NOT NULL DEFAULT 0,
    raw_meta_json        TEXT NOT NULL DEFAULT '',
    tombstone            INTEGER NOT NULL DEFAULT 0,
    updated_at_ms        INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, conversation_ext_id)
);
CREATE INDEX IF NOT EXISTS chat_conversations_list_idx
    ON chat_conversations (plugin_id, workspace_ext_id, tombstone, is_archived, last_activity_ts_ms DESC);

CREATE TABLE IF NOT EXISTS chat_messages (
    rowid                INTEGER PRIMARY KEY AUTOINCREMENT,
    plugin_id            TEXT NOT NULL,
    workspace_ext_id     TEXT NOT NULL,
    conversation_ext_id  TEXT NOT NULL,
    ext_msg_id           TEXT NOT NULL,
    client_msg_id        TEXT NOT NULL DEFAULT '',
    delivery_state       TEXT NOT NULL DEFAULT 'committed', -- committed | sending | failed
    delivery_error       TEXT NOT NULL DEFAULT '',
    ts_ms                INTEGER NOT NULL DEFAULT 0,
    seq                  INTEGER NOT NULL DEFAULT 0,
    sort_key             TEXT NOT NULL,
    msg_kind             TEXT NOT NULL DEFAULT 'user',
    sender_ext_id        TEXT NOT NULL DEFAULT '',
    thread_root_id       TEXT NOT NULL DEFAULT '',
    thread_broadcast     INTEGER NOT NULL DEFAULT 0,
    reply_to_ext_msg_id  TEXT NOT NULL DEFAULT '',
    reply_preview_json   TEXT NOT NULL DEFAULT '',
    text_md              TEXT NOT NULL DEFAULT '',
    plain_fallback       TEXT NOT NULL DEFAULT '',
    ext_tags_json        TEXT NOT NULL DEFAULT '',
    mentions_json        TEXT NOT NULL DEFAULT '[]',
    reactions_json       TEXT NOT NULL DEFAULT '[]',
    attachments_json     TEXT NOT NULL DEFAULT '[]',
    attachment_names     TEXT NOT NULL DEFAULT '',
    read_receipt_json    TEXT NOT NULL DEFAULT '',
    mail_meta_json       TEXT NOT NULL DEFAULT '',
    mail_subject         TEXT NOT NULL DEFAULT '',
    edited_ts_ms         INTEGER NOT NULL DEFAULT 0,
    deleted_at_ms        INTEGER NOT NULL DEFAULT 0,
    raw_meta_json        TEXT NOT NULL DEFAULT '',
    tombstone            INTEGER NOT NULL DEFAULT 0,
    updated_at_ms        INTEGER NOT NULL,
    UNIQUE (plugin_id, workspace_ext_id, conversation_ext_id, ext_msg_id)
);
CREATE INDEX IF NOT EXISTS chat_messages_timeline_idx
    ON chat_messages (plugin_id, workspace_ext_id, conversation_ext_id, sort_key, ext_msg_id);
CREATE INDEX IF NOT EXISTS chat_messages_thread_idx
    ON chat_messages (plugin_id, workspace_ext_id, conversation_ext_id, thread_root_id, sort_key, ext_msg_id);
CREATE INDEX IF NOT EXISTS chat_messages_client_id_idx
    ON chat_messages (plugin_id, workspace_ext_id, conversation_ext_id, client_msg_id)
    WHERE client_msg_id != '';

CREATE VIRTUAL TABLE IF NOT EXISTS chat_messages_fts USING fts5(
    plain_fallback,
    text_md,
    mail_subject,
    attachment_names,
    content='chat_messages',
    content_rowid='rowid',
    tokenize='unicode61'
);
CREATE TRIGGER IF NOT EXISTS chat_messages_ai AFTER INSERT ON chat_messages BEGIN
    INSERT INTO chat_messages_fts(rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES (new.rowid, replace(replace(replace(replace(replace(new.plain_fallback, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), replace(replace(replace(replace(replace(new.text_md, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), new.mail_subject, new.attachment_names);
END;
CREATE TRIGGER IF NOT EXISTS chat_messages_ad AFTER DELETE ON chat_messages BEGIN
    INSERT INTO chat_messages_fts(chat_messages_fts, rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES ('delete', old.rowid, replace(replace(replace(replace(replace(old.plain_fallback, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), replace(replace(replace(replace(replace(old.text_md, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), old.mail_subject, old.attachment_names);
END;
CREATE TRIGGER IF NOT EXISTS chat_messages_au AFTER UPDATE ON chat_messages BEGIN
    INSERT INTO chat_messages_fts(chat_messages_fts, rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES ('delete', old.rowid, replace(replace(replace(replace(replace(old.plain_fallback, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), replace(replace(replace(replace(replace(old.text_md, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), old.mail_subject, old.attachment_names);
    INSERT INTO chat_messages_fts(rowid, plain_fallback, text_md, mail_subject, attachment_names)
    VALUES (new.rowid, replace(replace(replace(replace(replace(new.plain_fallback, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), replace(replace(replace(replace(replace(new.text_md, '&#39;', ''''), '&#34;', '"'), '&lt;', '<'), '&gt;', '>'), '&amp;', '&'), new.mail_subject, new.attachment_names);
END;

CREATE TABLE IF NOT EXISTS chat_users (
    plugin_id        TEXT NOT NULL,
    workspace_ext_id TEXT NOT NULL,
    ext_user_id      TEXT NOT NULL,
    display_name     TEXT NOT NULL DEFAULT '',
    handle           TEXT NOT NULL DEFAULT '',
    email            TEXT NOT NULL DEFAULT '',
    department       TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL DEFAULT '',
    org_node_ext_id  TEXT NOT NULL DEFAULT '',
    avatar_ext_ref   TEXT NOT NULL DEFAULT '',
    avatar_blob_id   TEXT NOT NULL DEFAULT '',
    is_bot           INTEGER NOT NULL DEFAULT 0,
    is_self          INTEGER NOT NULL DEFAULT 0,
    raw_meta_json    TEXT NOT NULL DEFAULT '',
    tombstone        INTEGER NOT NULL DEFAULT 0,
    updated_at_ms    INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, ext_user_id)
);
CREATE INDEX IF NOT EXISTS chat_users_dept_idx
    ON chat_users (plugin_id, workspace_ext_id, tombstone, department, display_name);
CREATE INDEX IF NOT EXISTS chat_users_org_node_idx
    ON chat_users (plugin_id, workspace_ext_id, tombstone, org_node_ext_id, display_name);

CREATE TABLE IF NOT EXISTS chat_org_nodes (
    plugin_id              TEXT NOT NULL,
    workspace_ext_id       TEXT NOT NULL,
    org_node_ext_id        TEXT NOT NULL,
    parent_org_node_ext_id TEXT NOT NULL DEFAULT '',
    display_name           TEXT NOT NULL DEFAULT '',
    sort_order             INTEGER NOT NULL DEFAULT 0,
    member_count           INTEGER NOT NULL DEFAULT 0,
    leader_ext_user_id     TEXT NOT NULL DEFAULT '',
    raw_meta_json          TEXT NOT NULL DEFAULT '',
    tombstone              INTEGER NOT NULL DEFAULT 0,
    updated_at_ms          INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, org_node_ext_id)
);
CREATE INDEX IF NOT EXISTS chat_org_nodes_parent_idx
    ON chat_org_nodes (plugin_id, workspace_ext_id, tombstone, parent_org_node_ext_id, sort_order, display_name);

-- Strictly host-owned: NEVER written or clobbered by adapter cache/upsert.
CREATE TABLE IF NOT EXISTS chat_conversation_host_prefs (
    plugin_id                  TEXT NOT NULL,
    workspace_ext_id           TEXT NOT NULL,
    conversation_ext_id        TEXT NOT NULL,
    agent_read_opt_in          INTEGER NOT NULL DEFAULT 0, -- 0=false (fail-closed default)
    allow_approval_mode        INTEGER NOT NULL DEFAULT 0, -- 0=draft-only; 1=permits mode:"approval"
    local_last_read_ext_msg_id TEXT NOT NULL DEFAULT '',
    local_last_read_ts_ms      INTEGER NOT NULL DEFAULT 0,
    pinned_local               INTEGER NOT NULL DEFAULT 0,
    updated_at_ms              INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, workspace_ext_id, conversation_ext_id)
);

-- Shared draft & 1-click owner approval queue for external chat integration.
CREATE TABLE IF NOT EXISTS chat_proposals (
    proposal_id          TEXT PRIMARY KEY,
    plugin_id            TEXT NOT NULL,
    workspace_ext_id     TEXT NOT NULL,
    conversation_ext_id  TEXT NOT NULL,
    kind                 TEXT NOT NULL, -- 'message' | 'reaction'
    mode                 TEXT NOT NULL, -- 'draft' | 'approval'
    status               TEXT NOT NULL, -- 'draft_saved' | 'awaiting_owner_approval' | 'sent' | 'dismissed' | 'failed'
    proposer_session_key TEXT NOT NULL DEFAULT '',
    proposer_label       TEXT NOT NULL DEFAULT '',
    payload_json         TEXT NOT NULL,
    result_ext_msg_id    TEXT NOT NULL DEFAULT '',
    error_text           TEXT NOT NULL DEFAULT '',
    created_at_ms        INTEGER NOT NULL,
    updated_at_ms        INTEGER NOT NULL,
    resolved_at_ms       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS chat_proposals_pending_idx
    ON chat_proposals (plugin_id, workspace_ext_id, conversation_ext_id, status, created_at_ms DESC);

-- Host-owned top-right drawer instance handles (avoids modifying extensions-state.json).
CREATE TABLE IF NOT EXISTS chat_drawers (
    drawer_id        TEXT PRIMARY KEY,
    plugin_id        TEXT NOT NULL,
    domain           TEXT NOT NULL, -- 'chat' | 'mail'
    workspace_ext_id TEXT NOT NULL DEFAULT '',
    label            TEXT NOT NULL,
    icon             TEXT NOT NULL DEFAULT '',
    accent           TEXT NOT NULL DEFAULT '', -- blue | green | amber | purple | teal
    sort_order       INTEGER NOT NULL DEFAULT 0,
    hidden           INTEGER NOT NULL DEFAULT 0,
    created_at_ms    INTEGER NOT NULL,
    updated_at_ms    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS chat_drawers_order_idx
    ON chat_drawers (hidden, sort_order, created_at_ms);
`

func (p *Projector) Validate(recordType string, key map[string]string, data map[string]any) error {
	spec, ok := recordSpec(recordType)
	if !ok {
		return nil
	}
	for _, field := range spec.KeyFields {
		if key[field] == "" || !utf8.ValidString(key[field]) {
			return fmt.Errorf("%s: %s must be a non-empty UTF-8 ID", recordType, field)
		}
	}
	normalized, err := normalizedData(data)
	if err != nil {
		return fmt.Errorf("%s: %w", recordType, err)
	}
	allowed := make(map[string]bool, len(spec.Columns))
	for _, field := range spec.Columns {
		allowed[field] = true
	}
	for field, value := range normalized {
		if !allowed[field] {
			return fmt.Errorf("%s: unknown column %s", recordType, field)
		}
		var err error
		switch field {
		case "ts_ms", "last_activity_ts_ms", "last_read_ts_ms", "unread_count", "unread_mention_count", "member_count", "edited_ts_ms", "deleted_at_ms":
			err = integerValue(value, true)
		case "seq", "sort_order":
			err = integerValue(value, false)
		case "is_archived", "is_muted", "is_pinned", "thread_broadcast", "is_bot", "is_self":
			if _, ok := value.(bool); !ok {
				err = fmt.Errorf("must be a boolean")
			}
		case "mentions":
			err = validateMentions(value)
		case "reactions":
			err = validateObjectArray(value, func(m map[string]any) error {
				if err := requiredString(m, "emoji", true); err != nil {
					return err
				}
				if err := integerValue(m["count"], true); err != nil {
					return fmt.Errorf("count: %w", err)
				}
				if v, ok := m["reacted_by_self"]; ok {
					if _, ok := v.(bool); !ok {
						return fmt.Errorf("reacted_by_self must be a boolean")
					}
				}
				return nil
			})
		case "attachments":
			err = validateObjectArray(value, validateAttachmentObject)
		case "reply_preview", "read_receipt", "mail_meta":
			if value == nil && field != "mail_meta" {
				break
			}
			obj, ok := value.(map[string]any)
			if !ok {
				err = fmt.Errorf("must be an object")
				break
			}
			switch field {
			case "reply_preview":
				for _, k := range []string{"sender_name", "snippet"} {
					if e := requiredString(obj, k, false); e != nil {
						err = e
						break
					}
				}
			case "read_receipt":
				for _, k := range []string{"read_count", "unread_count"} {
					if e := integerValue(obj[k], true); e != nil {
						err = fmt.Errorf("%s: %w", k, e)
						break
					}
				}
				if err == nil {
					err = validateStrings(obj["read_by_ext_ids"])
				}
			case "mail_meta":
				err = requiredString(obj, "subject", false)
				if err == nil {
					err = validateStrings(obj["to"])
				}
				for _, k := range []string{"cc", "bcc"} {
					if v, ok := obj[k]; ok && err == nil {
						err = validateStrings(v)
					}
				}
				if v, ok := obj["in_reply_to"]; ok && v != nil && err == nil {
					if _, ok := v.(string); !ok {
						err = fmt.Errorf("in_reply_to must be a string")
					}
				}
				if v, ok := obj["is_starred"]; ok && err == nil {
					if _, ok := v.(bool); !ok {
						err = fmt.Errorf("is_starred must be a boolean")
					}
				}
			}
		default:
			if value == nil && nullableString(field) {
				break
			}
			str, ok := value.(string)
			if !ok || !utf8.ValidString(str) {
				err = fmt.Errorf("must be a UTF-8 string")
				break
			}
			switch field {
			case "kind":
				if !oneOf(str, "channel_public", "channel_private", "dm", "mpim", "mail_folder", "feed") {
					err = fmt.Errorf("invalid conversation kind")
				}
			case "msg_kind":
				if !oneOf(str, "user", "system", "bot", "notice") {
					err = fmt.Errorf("invalid message kind")
				}
			case "folder_role":
				if !oneOf(str, "", "inbox", "sent", "drafts", "trash", "archive", "junk") {
					err = fmt.Errorf("invalid folder role")
				}
			case "sort_key":
				if len(str) > 128 {
					err = fmt.Errorf("exceeds 128 UTF-8 bytes")
				}
			case "raw_meta_json":
				if len(str) > 16*1024 {
					err = fmt.Errorf("exceeds 16 KiB")
				} else if str != "" {
					var obj map[string]any
					if e := json.Unmarshal([]byte(str), &obj); e != nil || obj == nil {
						err = fmt.Errorf("must encode a JSON object")
					}
				}
			}
		}
		if err != nil {
			return fmt.Errorf("%s.%s: %w", recordType, field, err)
		}
	}
	if recordType == "chat.message" {
		if _, ok := normalized["ts_ms"]; !ok {
			return fmt.Errorf("chat.message.ts_ms is required")
		}
	} else {
		if err := requiredString(normalized, "display_name", true); err != nil {
			return fmt.Errorf("%s: %w", recordType, err)
		}
	}
	if recordType == "chat.conversation" {
		if err := requiredString(normalized, "kind", true); err != nil {
			return err
		}
	}
	return nil
}

func nullableString(field string) bool {
	return oneOf(field, "icon_ext_ref", "icon_blob_id", "raw_meta_json", "parent_ext_id", "last_read_ext_msg_id", "client_msg_id", "sort_key", "sender_ext_id", "thread_root_id", "reply_to_ext_msg_id", "ext_tags_json", "email", "department", "title", "org_node_ext_id", "avatar_ext_ref", "avatar_blob_id", "parent_org_node_ext_id", "leader_ext_user_id")
}

func requiredString(m map[string]any, field string, nonempty bool) error {
	s, ok := m[field].(string)
	if !ok || !utf8.ValidString(s) || (nonempty && s == "") {
		return fmt.Errorf("%s must be a valid string (non-empty: %t)", field, nonempty)
	}
	return nil
}

// Parse integer-valued JSON numbers without floating-point rounding or expanding
// an untrusted exponent into a large allocation.
func integerNumber(value any) (int64, bool) {
	n, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	raw := string(n)
	if i, err := n.Int64(); err == nil {
		return i, true
	}
	negative := strings.HasPrefix(raw, "-")
	raw = strings.TrimPrefix(raw, "-")
	mantissa, exponent := raw, ""
	if i := strings.IndexAny(raw, "eE"); i >= 0 {
		mantissa, exponent = raw[:i], raw[i+1:]
	}
	fraction := 0
	if i := strings.IndexByte(mantissa, '.'); i >= 0 {
		fraction = len(mantissa) - i - 1
		mantissa = mantissa[:i] + mantissa[i+1:]
	}
	digits := strings.TrimLeft(mantissa, "0")
	if digits == "" {
		return 0, true
	}
	exp := int64(0)
	if exponent != "" {
		var err error
		exp, err = strconv.ParseInt(exponent, 10, 64)
		bound := int64(len(raw) + 20)
		if err != nil || exp > bound || exp < -bound {
			return 0, false
		}
	}
	shift := exp - int64(fraction)
	if shift < 0 {
		trim := -shift
		if trim >= int64(len(digits)) || strings.Trim(digits[len(digits)-int(trim):], "0") != "" {
			return 0, false
		}
		digits = digits[:len(digits)-int(trim)]
	} else {
		if int64(len(digits))+shift > 19 {
			return 0, false
		}
		digits += strings.Repeat("0", int(shift))
	}
	if negative {
		digits = "-" + digits
	}
	i, err := strconv.ParseInt(digits, 10, 64)
	return i, err == nil
}
func integerValue(value any, nonnegative bool) error {
	n, ok := integerNumber(value)
	if !ok || (nonnegative && n < 0) {
		return fmt.Errorf("must be an int64 (nonnegative: %t)", nonnegative)
	}
	return nil
}
func validateObjectArray(value any, fn func(map[string]any) error) error {
	if value == nil {
		return nil
	}
	arr, ok := value.([]any)
	if !ok {
		return fmt.Errorf("must be an array")
	}
	for i, v := range arr {
		obj, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("item %d must be an object", i)
		}
		if err := fn(obj); err != nil {
			return fmt.Errorf("item %d: %w", i, err)
		}
	}
	return nil
}
func validateStrings(value any) error {
	if value == nil {
		return nil
	}
	arr, ok := value.([]any)
	if !ok {
		return fmt.Errorf("must be a string array")
	}
	for _, v := range arr {
		if s, ok := v.(string); !ok || !utf8.ValidString(s) {
			return fmt.Errorf("must be a string array")
		}
	}
	return nil
}
func normalizedData(data map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return nil, err
	}
	return obj, nil
}
func oneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}
func int64Data(value any) int64 { n, _ := integerNumber(value); return n }
func SynthesizeSortKey(tsMS, seq int64) string {
	return fmt.Sprintf("%020d:%020d", max(int64(0), tsMS), max(int64(0), seq))
}
func stringData(value any) string { s, _ := value.(string); return s }
func jsonData(value any, fallback string) string {
	if value == nil {
		return fallback
	}
	b, _ := json.Marshal(value)
	return string(b)
}
func ftsQuery(query string) string {
	words := strings.Fields(query)
	for i, word := range words {
		words[i] = `"` + strings.ReplaceAll(word, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}

// validateAttachmentObject validates one attachments[] entry.
//
// External-link entries (external_link: true, or a string external_link)
// are retained as metadata links without payload bytes, so ext_ref,
// filename, mime and size_bytes are optional for them — but still
// type-checked whenever provided, so adapters that populate the legacy
// fields alongside external_link keep passing. Their target must be an
// actual valid HTTP(S) URL resolved from url, external_url, or a string
// external_link carrying the link itself. The sole legacy rescue is a
// complete legacy entry (all four fields present and valid) whose
// ext_ref itself is the HTTP(S) URL and which carries no explicit URL;
// link-only entries get no ext_ref rescue. A content_id, when present,
// must be a string (its normalization/validation happens silently at
// archive ingest, never as a -32602 here). Non-external entries keep
// the strict legacy requirements unchanged.
func validateAttachmentObject(m map[string]any) error {
	if v, ok := m["content_id"]; ok && v != nil {
		if _, ok := v.(string); !ok {
			return fmt.Errorf("content_id must be a string")
		}
	}
	if v, ok := m["external_link"]; ok && v != nil {
		switch v.(type) {
		case bool, string:
		default:
			return fmt.Errorf("external_link must be a boolean or string")
		}
	}
	for _, k := range []string{"thumb_ext_ref", "blob_id"} {
		if v, ok := m[k]; ok && v != nil {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("%s must be a string", k)
			}
		}
	}
	optionalString := func(field string) error {
		if v, ok := m[field]; ok && v != nil {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("%s must be a string", field)
			}
		}
		return nil
	}
	if externalLinkOf(m) {
		for _, k := range []string{"ext_ref", "filename", "mime", "url", "external_url"} {
			if err := optionalString(k); err != nil {
				return err
			}
		}
		if v, ok := m["size_bytes"]; ok && v != nil {
			if err := integerValue(v, true); err != nil {
				return fmt.Errorf("size_bytes: %w", err)
			}
		}
		if explicit := externalExplicitURL(m); explicit != "" {
			if !validHTTPURL(explicit) {
				return fmt.Errorf("external_link requires a valid http(s) URL")
			}
			return nil
		}
		if legacyAttachmentComplete(m) && validHTTPURL(stringData(m["ext_ref"])) {
			return nil
		}
		return fmt.Errorf("external_link requires a valid http(s) URL")
	}
	for _, k := range []string{"ext_ref", "filename", "mime"} {
		if err := requiredString(m, k, true); err != nil {
			return err
		}
	}
	if err := integerValue(m["size_bytes"], true); err != nil {
		return fmt.Errorf("size_bytes: %w", err)
	}
	// A url/external_url on a regular entry is still an external target
	// at archive import; never let a non-HTTP(S) one through here.
	for _, k := range []string{"url", "external_url"} {
		if err := optionalString(k); err != nil {
			return err
		}
		if trimmed := strings.TrimSpace(stringData(m[k])); trimmed != "" && !validHTTPURL(trimmed) {
			return fmt.Errorf("%s requires a valid http(s) URL", k)
		}
	}
	return nil
}

// legacyAttachmentComplete reports whether m carries the full legacy
// attachment field set (non-empty ext_ref/filename/mime and a present,
// valid size_bytes) that pre-relaxation adapters always sent.
func legacyAttachmentComplete(m map[string]any) bool {
	for _, k := range []string{"ext_ref", "filename", "mime"} {
		if err := requiredString(m, k, true); err != nil {
			return false
		}
	}
	v, ok := m["size_bytes"]
	return ok && v != nil && integerValue(v, true) == nil
}

func validateMentions(value any) error {
	return validateObjectArray(value, func(m map[string]any) error {
		if err := requiredString(m, "ext_user_id", true); err != nil {
			return err
		}
		if v, ok := m["display_name"]; ok && v != nil {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("display_name must be a string")
			}
		}
		if v, ok := m["offset"]; ok {
			return integerValue(v, true)
		}
		return nil
	})
}
