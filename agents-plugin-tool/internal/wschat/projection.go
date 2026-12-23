package wschat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsext"
)

var _ wsext.RecordProjector = (*Projector)(nil)

var recordSpecs = RecordTypes()

func recordSpec(name string) (wsext.RecordTypeSpec, bool) {
	for _, spec := range recordSpecs {
		if spec.Name == name {
			return spec, true
		}
	}
	return wsext.RecordTypeSpec{}, false
}
func projectionTable(name string) string {
	switch name {
	case "chat.workspace":
		return "chat_workspaces"
	case "chat.conversation":
		return "chat_conversations"
	case "chat.message":
		return "chat_messages"
	case "chat.user":
		return "chat_users"
	case "chat.org_node":
		return "chat_org_nodes"
	}
	return ""
}
func projectionColumn(field string) string {
	switch field {
	case "workspace_id":
		return "workspace_ext_id"
	case "conv_id":
		return "conversation_ext_id"
	case "reply_preview", "mentions", "reactions", "attachments", "read_receipt", "mail_meta":
		return field + "_json"
	}
	return field
}

// Projector owns no database connection and never publishes from a SQL hook.
type Projector struct {
	installed   []string
	logf        func(string, ...any)
	afterCommit func(string, []wsext.ProjectionEvent)
}

func NewProjector(installedPluginIDs []string, logf func(string, ...any), afterCommit func(string, []wsext.ProjectionEvent)) *Projector {
	return &Projector{installed: append([]string(nil), installedPluginIDs...), logf: logf, afterCommit: afterCommit}
}

// projectionBackfillPageSize bounds how many narrow ext_records identities
// Migrate materializes at once. Payloads (data_json) are never part of a page:
// they are fetched one row at a time only for rows that actually need work.
const projectionBackfillPageSize = 256

func (p *Projector) Migrate(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, projectionDDL); err != nil {
		return err
	}
	if err := migrateVisibleFTS(ctx, tx); err != nil {
		return err
	}
	// Page narrow identities by rowid keyset and close each page's rows before
	// any projection write: the cache holds one connection, and updates must
	// not run against an open cursor. Only missing projections and legacy
	// chat.message rows still needing the markup upgrade are candidates;
	// already-projected mail history (however large its retained bodies) is
	// filtered by the indexed exists/needsMarkup queries below before any
	// data_json is read, so startup memory stays bounded by one page plus a
	// single payload rather than by the whole retained history.
	type source struct {
		rowid             int64
		plugin, kind, key string
		tomb              bool
		updated           int64
	}
	sources := make([]source, 0, projectionBackfillPageSize)
	var afterRowID int64
	for {
		sources = sources[:0]
		rows, err := tx.QueryContext(ctx, `SELECT rowid,plugin_id,record_type,key_json,tombstone,updated_at FROM ext_records WHERE record_type IN ('chat.workspace','chat.conversation','chat.message','chat.user','chat.org_node') AND rowid > ? ORDER BY rowid LIMIT ?`, afterRowID, projectionBackfillPageSize)
		if err != nil {
			return err
		}
		for rows.Next() {
			var s source
			if err := rows.Scan(&s.rowid, &s.plugin, &s.kind, &s.key, &s.tomb, &s.updated); err != nil {
				rows.Close()
				return err
			}
			sources = append(sources, s)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(sources) == 0 {
			break
		}
		for _, s := range sources {
			var key map[string]string
			if err := json.Unmarshal([]byte(s.key), &key); err != nil {
				p.log("chat backfill skipped %s/%s: invalid normalized key", s.plugin, s.kind)
				continue
			}
			// Fill absent projections and upgrade Phase 1 live message displays from
			// retained raw data. Host preferences remain in their separate table.
			// The projection primary keys index these lookups, so filtering here
			// costs no payload read for rows that are already projected.
			spec, _ := recordSpec(s.kind)
			where, args := identityWhere(s.plugin, spec, key)
			needsProjection := false
			if s.kind == "chat.message" {
				var needsMarkup bool
				err := tx.QueryRowContext(ctx, "SELECT ext_tags_json='' AND deleted_at_ms=0 AND tombstone=0 FROM chat_messages WHERE "+where, args...).Scan(&needsMarkup)
				switch {
				case errors.Is(err, sql.ErrNoRows):
					needsProjection = true // absent projection
				case err != nil:
					return err
				case needsMarkup:
					needsProjection = true // legacy display awaiting markup upgrade
				}
			} else {
				var exists int
				if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+projectionTable(s.kind)+" WHERE "+where+")", args...).Scan(&exists); err != nil {
					return err
				}
				needsProjection = exists == 0
			}
			if !needsProjection {
				continue
			}
			if s.tomb {
				if _, err := p.OnTombstone(ctx, tx, s.plugin, s.kind, key, s.updated); err != nil {
					return err
				}
				continue
			}
			// One payload at a time, only for a row proven to need projection.
			var dataJSON string
			if err := tx.QueryRowContext(ctx, "SELECT data_json FROM ext_records WHERE rowid=?", s.rowid).Scan(&dataJSON); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				return err
			}
			var data map[string]any
			dec := json.NewDecoder(bytes.NewBufferString(dataJSON))
			dec.UseNumber()
			if err := dec.Decode(&data); err != nil {
				p.log("chat backfill skipped %s/%s: invalid record JSON", s.plugin, s.kind)
				continue
			}
			if err := p.Validate(s.kind, key, data); err != nil {
				p.log("chat backfill skipped %s/%s: %v", s.plugin, s.kind, err)
				continue
			}
			if _, err := p.OnUpsert(ctx, tx, s.plugin, wsext.ProjectedRecord{Type: s.kind, Key: key, Data: data, UpdatedAt: s.updated}); err != nil {
				return err
			}
		}
		afterRowID = sources[len(sources)-1].rowid
		if len(sources) < projectionBackfillPageSize {
			break
		}
	}
	if len(p.installed) == 0 {
		p.log("chat orphan purge skipped: installed-plugin snapshot is unavailable or empty")
		return nil
	}
	args := make([]any, len(p.installed))
	for i, id := range p.installed {
		args[i] = id
	}
	for _, table := range projectionTables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE plugin_id NOT IN ("+placeholders(len(args))+")", args...); err != nil {
			return err
		}
	}
	return nil
}

var projectionTables = []string{"chat_messages", "chat_conversations", "chat_workspaces", "chat_users", "chat_org_nodes", "chat_conversation_host_prefs", "chat_proposals", "chat_drawers"}

func (p *Projector) log(format string, args ...any) {
	if p.logf != nil {
		p.logf(format, args...)
	}
}

func identityWhere(plugin string, spec wsext.RecordTypeSpec, key map[string]string) (string, []any) {
	parts := []string{"plugin_id = ?"}
	args := []any{plugin}
	for _, field := range spec.KeyFields {
		parts = append(parts, projectionColumn(field)+" = ?")
		args = append(args, key[field])
	}
	return strings.Join(parts, " AND "), args
}
func placeholders(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }

func (p *Projector) OnUpsert(ctx context.Context, tx *sql.Tx, pluginID string, rec wsext.ProjectedRecord) ([]wsext.ProjectionEvent, error) {
	spec, ok := recordSpec(rec.Type)
	if !ok {
		return nil, nil
	}
	data, err := normalizedData(rec.Data)
	if err != nil {
		return nil, err
	}
	values := map[string]any{"plugin_id": pluginID, "tombstone": 0, "updated_at_ms": rec.UpdatedAt}
	keys := []string{"plugin_id"}
	for _, key := range spec.KeyFields {
		col := projectionColumn(key)
		keys = append(keys, col)
		values[col] = rec.Key[key]
	}
	for _, field := range spec.Columns {
		values[projectionColumn(field)] = projectionValue(field, data[field])
	}
	reconciled := false
	if rec.Type == "chat.message" {
		clientID := stringData(data["client_msg_id"])
		if clientID != "" {
			result, err := tx.ExecContext(ctx, `DELETE FROM chat_messages WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND client_msg_id=? AND (substr(ext_msg_id,1,8)='pending:' OR delivery_state!='committed')`, pluginID, rec.Key["workspace_id"], rec.Key["conv_id"], clientID)
			if err != nil {
				return nil, err
			}
			count, err := result.RowsAffected()
			if err != nil {
				return nil, err
			}
			reconciled = count > 0
		}
		values["delivery_state"] = "committed"
		values["delivery_error"] = ""
		if values["sort_key"] == "" {
			values["sort_key"] = SynthesizeSortKey(int64Data(data["ts_ms"]), int64Data(data["seq"]))
		}
		values["text_md"], values["plain_fallback"], values["ext_tags_json"] = projectedMessageText(data)
		names := []string{}
		if arr, ok := data["attachments"].([]any); ok {
			for _, v := range arr {
				if obj, ok := v.(map[string]any); ok {
					names = append(names, stringData(obj["filename"]))
				}
			}
		}
		values["attachment_names"] = strings.Join(names, "\n")
		subject := ""
		if obj, ok := data["mail_meta"].(map[string]any); ok {
			subject = stringData(obj["subject"])
		}
		values["mail_subject"] = subject
		if int64Data(data["deleted_at_ms"]) > 0 {
			clearSearchText(values)
		}
	}
	if err := upsertProjection(ctx, tx, projectionTable(rec.Type), keys, values); err != nil {
		return nil, err
	}
	kind := projectionEventKind(rec.Type)
	if rec.Type == "chat.message" {
		kind = "message.upsert"
		if int64Data(data["deleted_at_ms"]) > 0 {
			kind = "message.deleted"
		} else if reconciled {
			kind = "message.reconciled"
		}
	}
	payload := projectionPayload(pluginID, rec.Type, rec.Key)
	if rec.Type == "chat.message" {
		payload["client_msg_id"] = stringData(data["client_msg_id"])
	}
	return []wsext.ProjectionEvent{{Kind: kind, Payload: payload}}, nil
}

// projectedMessageText returns the display-normalized text fields for a
// merged chat.message payload, exactly as the chat projection stores them.
// The mail archive envelope reuses it so archived text matches live
// display/search normalization. Retroactive archiving from existing
// projection rows passes projectedText instead (already normalized).
func projectedMessageText(data map[string]any) (textMD, plainFallback, extTagsJSON string) {
	markup := ParseWsextMarkup(stringData(data["text_md"]), stringData(data["plain_fallback"]))
	return sanitizeMarkupText(stringData(data["text_md"])), markup.PlainFallback, markup.JSON()
}

func projectionValue(field string, value any) any {
	switch field {
	case "ts_ms", "seq", "last_activity_ts_ms", "last_read_ts_ms", "unread_count", "unread_mention_count", "member_count", "edited_ts_ms", "deleted_at_ms", "sort_order":
		return int64Data(value)
	case "is_archived", "is_muted", "is_pinned", "thread_broadcast", "is_bot", "is_self":
		b, _ := value.(bool)
		return b
	case "mentions", "reactions":
		return jsonData(value, "[]")
	case "attachments":
		return normalizedAttachmentsJSON(value)
	case "reply_preview", "read_receipt", "mail_meta":
		return jsonData(value, "")
	case "msg_kind":
		if value == nil {
			return "user"
		}
	}
	return stringData(value)
}

// normalizedAttachmentsJSON marshals attachments for the chat projection
// with external_link canonicalized to the typed bool the Attachment
// record decodes (queries.go): adapters may send the link itself as a
// string external_link, which must never reach storage verbatim or the
// typed decode fails. A string link also fills url when neither url nor
// external_url carries a valid HTTP(S) target, and a complete legacy
// entry's HTTP(S) ext_ref rescues an otherwise target-less external
// entry the same way archive import resolves it. All other fields
// (content_id included) pass through verbatim.
func normalizedAttachmentsJSON(value any) string {
	arr, ok := value.([]any)
	if !ok {
		return jsonData(value, "[]")
	}
	out := make([]any, len(arr))
	for i, item := range arr {
		obj, ok := item.(map[string]any)
		if !ok {
			out[i] = item
			continue
		}
		clean := make(map[string]any, len(obj))
		for k, v := range obj {
			clean[k] = v
		}
		isExternal := false
		switch v := clean["external_link"].(type) {
		case bool:
			isExternal = v
		case string:
			trimmed := strings.TrimSpace(v)
			isExternal = trimmed != "" && !strings.EqualFold(trimmed, "false")
			clean["external_link"] = isExternal
			if isExternal && validHTTPURL(trimmed) && strings.TrimSpace(stringData(clean["url"])) == "" && strings.TrimSpace(stringData(clean["external_url"])) == "" {
				clean["url"] = trimmed
			}
		}
		if isExternal && strings.TrimSpace(stringData(clean["url"])) == "" {
			if eu := strings.TrimSpace(stringData(clean["external_url"])); validHTTPURL(eu) {
				clean["url"] = eu
			} else if legacyAttachmentComplete(clean) {
				if er := strings.TrimSpace(stringData(clean["ext_ref"])); validHTTPURL(er) {
					clean["url"] = er
				}
			}
		}
		out[i] = clean
	}
	return jsonData(out, "[]")
}

func clearSearchText(values map[string]any) {
	for _, field := range []string{"plain_fallback", "text_md", "mail_subject", "attachment_names", "ext_tags_json"} {
		values[field] = ""
	}
}

// All dynamic SQL identifiers originate in the static record specifications.
func upsertProjection(ctx context.Context, tx *sql.Tx, table string, keys []string, values map[string]any) error {
	columns := make([]string, 0, len(values))
	for col := range values {
		columns = append(columns, col)
	}
	// Stable statement text also keeps SQLite's prepared-statement work bounded.
	slices.Sort(columns)
	args := make([]any, 0, len(columns))
	updates := make([]string, 0, len(columns))
	for _, col := range columns {
		args = append(args, values[col])
		if !oneOf(col, keys...) {
			updates = append(updates, col+"=excluded."+col)
		}
	}
	query := "INSERT INTO " + table + " (" + strings.Join(columns, ",") + ") VALUES (" + placeholders(len(args)) + ") ON CONFLICT (" + strings.Join(keys, ",") + ") DO UPDATE SET " + strings.Join(updates, ",")
	_, err := tx.ExecContext(ctx, query, args...)
	return err
}

func (p *Projector) OnTombstone(ctx context.Context, tx *sql.Tx, pluginID, recordType string, key map[string]string, nowMS int64) ([]wsext.ProjectionEvent, error) {
	spec, ok := recordSpec(recordType)
	if !ok {
		return nil, nil
	}
	// Insert a minimal row even when the upstream removal precedes its creation.
	// On conflict retain non-search fields for reconciliation and hidden children.
	columns := []string{"plugin_id", "tombstone", "updated_at_ms"}
	args := []any{pluginID, 1, nowMS}
	keys := []string{"plugin_id"}
	for _, field := range spec.KeyFields {
		col := projectionColumn(field)
		columns = append(columns, col)
		keys = append(keys, col)
		args = append(args, key[field])
	}
	updates := []string{"tombstone=1", "updated_at_ms=excluded.updated_at_ms"}
	if recordType == "chat.conversation" {
		columns = append(columns, "kind")
		args = append(args, "")
	}
	if recordType == "chat.message" {
		columns = append(columns, "sort_key")
		args = append(args, SynthesizeSortKey(0, 0))
		for _, col := range []string{"plain_fallback", "text_md", "mail_subject", "attachment_names", "ext_tags_json"} {
			updates = append(updates, col+"=''")
		}
	}
	query := "INSERT INTO " + projectionTable(recordType) + " (" + strings.Join(columns, ",") + ") VALUES (" + placeholders(len(args)) + ") ON CONFLICT (" + strings.Join(keys, ",") + ") DO UPDATE SET " + strings.Join(updates, ",")
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return nil, err
	}
	payload := projectionPayload(pluginID, recordType, key)
	payload["tombstone"] = true
	return []wsext.ProjectionEvent{{Kind: projectionEventKind(recordType), Payload: payload}}, nil
}
func projectionPayload(plugin, recordType string, key map[string]string) map[string]any {
	payload := map[string]any{"plugin_id": plugin}
	for field, value := range key {
		payload[projectionColumn(field)] = value
	}
	return payload
}
func projectionEventKind(recordType string) string {
	switch recordType {
	case "chat.workspace":
		return "workspace.updated"
	case "chat.conversation":
		return "conversation.updated"
	case "chat.message":
		return "message.deleted"
	case "chat.user":
		return "user.updated"
	case "chat.org_node":
		return "org_node.updated"
	}
	return ""
}
func (p *Projector) OnDeletePlugin(ctx context.Context, tx *sql.Tx, pluginID string) error {
	for _, table := range projectionTables {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE plugin_id=?", pluginID); err != nil {
			return err
		}
	}
	return nil
}
func (p *Projector) AfterCommit(pluginID string, events []wsext.ProjectionEvent) {
	if p.afterCommit != nil && len(events) > 0 {
		p.afterCommit(pluginID, events)
	}
}
