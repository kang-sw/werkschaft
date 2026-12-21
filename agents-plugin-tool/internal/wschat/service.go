package wschat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// Options supplies clocks and committed event delivery without a UI dependency.
type Options struct {
	Now     func() time.Time
	Publish func(string, []wsext.ProjectionEvent)
	// MailArchive, when non-nil, federates retained mail-archive rows
	// into Store.Search and Store.AuthorizedSearch. Hosts should pass the
	// same *wsmailarchive.Store they hand to RegisterWithMailArchive for
	// copy-on-upsert ingestion; leaving it nil keeps search legacy-only.
	MailArchive *wsmailarchive.Store
}

// Service owns host mutations and optional adapter RPCs. Structured history
// uses storage type 4; preferences/drawers use type 2 and proposals type 3,
// all on CacheStore's existing held SQLite connection. Blobs remain type 5.
type Service struct {
	*Store
	runtime    Runtime
	blobs      *wsext.BlobStore
	opts       Options
	sendMu     sync.Mutex
	proposalMu sync.Mutex
	// mailActionMu serializes whole MailAction operations (validate,
	// RPC, sync, archive update) so concurrent bulk actions cannot
	// interleave archive writes or duplicate folder creation. It is a
	// service-level mutex only; no cache lock is held across the RPC.
	mailActionMu sync.Mutex
	// mailDraftMu serializes mail-draft mutations against draft sends
	// (mail_draft_send.go): a send snapshots the draft, performs the
	// adapter RPC with no database lock held, then CAS-settles the draft.
	// Holding this in-process mutex across the RPC makes "no edit lands
	// mid-send" a process-level invariant (the archive store is owned by
	// this one daemon process); the revision CAS at settle remains as
	// belt and braces. It is never held while calling other draft
	// methods (no re-entry).
	mailDraftMu sync.Mutex
	// mailUnsupportedMu guards mailUnsupported, the per-action
	// degraded registry: a mail method the adapter answered -32601
	// for, keyed by plugin + runtime instance + method (see
	// mail_action_sync.go). In-memory only, so it resets on restart;
	// the instance key additionally scopes it to the current adapter
	// process, so a restarted adapter is re-probed cleanly.
	mailUnsupportedMu sync.Mutex
	mailUnsupported   map[mailUnsupportedKey]struct{}
}

func NewService(cache *wsext.CacheStore, runtime Runtime, blobs *wsext.BlobStore, opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Service{Store: NewStoreWithMailArchive(cache, opts.MailArchive), runtime: runtime, blobs: blobs, opts: opts}
}

// Register installs the record registry and projection before any adapter runs.
// It does not archive mail; hosts serving mail adapters should use
// RegisterWithMailArchive so ingestion fails closed (no acknowledgement)
// when the mail archive is unavailable instead of silently skipping the
// durable local copy.
func Register(ctx context.Context, cache *wsext.CacheStore, installed []string, logf func(string, ...any), publish func(string, []wsext.ProjectionEvent)) error {
	for _, spec := range RecordTypes() {
		if err := cache.RegisterRecordType(spec); err != nil {
			return err
		}
	}
	return cache.RegisterProjector(ctx, NewProjector(installed, logf, publish))
}

// RegisterWithMailArchive is Register plus the copy-on-upsert mail archive
// batch hook. It registers successfully even when archive (or blobs) is
// nil: non-mail chat keeps working, while every mail record fails closed
// with ErrMailArchiveUnavailable before the upsert is acknowledged. With a
// live archive, accepted mail envelopes are committed to mail-archive.sqlite
// (including streamed legacy-payload imports) before cache/upsert returns,
// so a supervisor must not advance its sync cursor past a failed batch;
// replaying the batch is idempotent.
func RegisterWithMailArchive(ctx context.Context, cache *wsext.CacheStore, installed []string, logf func(string, ...any), publish func(string, []wsext.ProjectionEvent), archive *wsmailarchive.Store, blobs *wsext.BlobStore) error {
	if err := Register(ctx, cache, installed, logf, publish); err != nil {
		return err
	}
	cache.RegisterBatchHook(newMailArchiveSink(cache, archive, blobs))
	return nil
}

func (s *Service) publish(plugin, kind string, payload any) {
	if s.opts.Publish != nil {
		s.opts.Publish(plugin, []wsext.ProjectionEvent{{Kind: kind, Payload: payload}})
	}
}
func (s *Service) capabilities(ctx context.Context, plugin string) (Capabilities, wsext.AdapterLimits, error) {
	if err := wsext.ValidatePluginID(plugin); err != nil {
		return nil, wsext.AdapterLimits{}, invalid(err.Error())
	}
	if s.runtime == nil {
		return nil, wsext.AdapterLimits{}, errors.New("chat adapter unavailable")
	}
	snap, ok := s.runtime.Snapshot(plugin)
	if !ok || !snap.Enabled {
		return nil, wsext.AdapterLimits{}, errors.New("chat adapter unavailable")
	}
	if !snap.Running && snap.Capabilities == nil {
		if err := s.runtime.Call(ctx, plugin, wsext.MethodExtPing, map[string]any{}, nil); err != nil {
			return nil, wsext.AdapterLimits{}, err
		}
		snap, ok = s.runtime.Snapshot(plugin)
		if !ok {
			return nil, wsext.AdapterLimits{}, errors.New("chat adapter unavailable")
		}
	}
	caps, err := ParseCapabilities(snap.Capabilities, snap.Limits)
	return caps, snap.Limits, err
}
func rpcData(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	err = dec.Decode(&data)
	return data, err
}
func record(kind string, key map[string]any, data map[string]any) wsext.CacheUpsertRecord {
	return wsext.CacheUpsertRecord{Type: kind, Key: key, Data: data}
}
func targetKey(p MessageTarget) map[string]any {
	return map[string]any{"workspace_id": p.WorkspaceID, "conv_id": p.ConversationExtID, "ext_msg_id": p.ExtMsgID}
}
func (s *Service) upsert(ctx context.Context, plugin string, records ...wsext.CacheUpsertRecord) error {
	result, err := s.cache.Upsert(ctx, plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: records})
	if err != nil {
		return err
	}
	if len(result.Rejected) > 0 {
		return invalid(result.Rejected[0].Message)
	}
	return nil
}
func (s *Service) sendData(p SendParams) (map[string]any, error) {
	attachments := make([]map[string]any, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		attachments = append(attachments, map[string]any{"ext_ref": "blob:" + a.BlobID, "blob_id": a.BlobID, "filename": a.Filename, "mime": a.MIME, "size_bytes": a.SizeBytes})
	}
	data := map[string]any{"client_msg_id": p.ClientMsgID, "text_md": p.TextMD, "thread_root_id": p.ThreadRootID, "thread_broadcast": p.ThreadBroadcast, "reply_to_ext_msg_id": p.ReplyToExtMsgID, "mentions": p.Mentions, "attachments": attachments}
	if p.MailMeta != nil {
		data["mail_meta"] = p.MailMeta
	}
	// Canonical JSON values also let the projector's validation inspect typed inputs.
	return rpcData(data)
}
func (s *Service) prepareSend(ctx context.Context, plugin string, p *SendParams) (map[string]any, error) {
	caps, limits, err := s.capabilities(ctx, plugin)
	if err != nil {
		return nil, err
	}
	// Resolve ownership and canonical metadata, never trust a caller-supplied path.
	for i, a := range p.Attachments {
		if s.blobs == nil {
			return nil, invalid("blob store unavailable")
		}
		meta, path, err := s.blobs.OpenBlob(ctx, plugin, a.BlobID)
		if err != nil {
			return nil, err
		}
		p.Attachments[i] = OutboundAttachment{BlobID: meta.BlobID, Path: path, Filename: meta.Filename, MIME: meta.Mime, SizeBytes: meta.SizeBytes}
	}
	if err := validateSend(*p, caps, limits); err != nil {
		return nil, err
	}
	data, err := s.sendData(*p)
	if err != nil {
		return nil, err
	}
	data["ts_ms"] = s.opts.Now().UnixMilli()
	if err := NewProjector(nil, nil, nil).Validate("chat.message", map[string]string{"workspace_id": p.WorkspaceID, "conv_id": p.ConversationExtID, "ext_msg_id": "pending:" + p.ClientMsgID}, data); err != nil {
		return nil, invalid(err.Error())
	}
	return data, nil
}

// Send performs one user-requested attempt; retries reuse client_msg_id.
func (s *Service) Send(ctx context.Context, plugin string, p SendParams) (SendResult, error) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if p.ClientMsgID == "" {
		p.ClientMsgID = "cmsg_" + uuid.NewString()
	}
	data, err := s.prepareSend(ctx, plugin, &p)
	if err != nil {
		return SendResult{}, err
	}
	var existing SendResult
	attachmentNames := make([]string, 0, len(p.Attachments))
	for _, a := range p.Attachments {
		attachmentNames = append(attachmentNames, a.Filename)
	}
	mailSubject := ""
	if p.MailMeta != nil {
		mailSubject = p.MailMeta.Subject
	}
	markup := ParseWsextMarkup(p.TextMD, "")
	now := s.opts.Now().UnixMilli()
	err = s.cache.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		existing = SendResult{}
		err := tx.QueryRowContext(ctx, `SELECT ext_msg_id,ts_ms,seq,sort_key,client_msg_id FROM chat_messages WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND client_msg_id=? AND delivery_state='committed' ORDER BY ext_msg_id LIMIT 1`, plugin, p.WorkspaceID, p.ConversationExtID, p.ClientMsgID).Scan(&existing.ExtMsgID, &existing.TsMs, &existing.Seq, &existing.SortKey, &existing.ClientMsgID)
		if err == nil {
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO chat_messages(plugin_id,workspace_ext_id,conversation_ext_id,ext_msg_id,client_msg_id,delivery_state,ts_ms,sort_key,text_md,plain_fallback,ext_tags_json,mentions_json,attachments_json,mail_meta_json,thread_root_id,thread_broadcast,reply_to_ext_msg_id,attachment_names,mail_subject,updated_at_ms) VALUES(?,?,?,?,?,'sending',?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(plugin_id,workspace_ext_id,conversation_ext_id,ext_msg_id) DO UPDATE SET delivery_state='sending',delivery_error='',text_md=excluded.text_md,plain_fallback=excluded.plain_fallback,ext_tags_json=excluded.ext_tags_json,mentions_json=excluded.mentions_json,attachments_json=excluded.attachments_json,mail_meta_json=excluded.mail_meta_json,thread_root_id=excluded.thread_root_id,thread_broadcast=excluded.thread_broadcast,reply_to_ext_msg_id=excluded.reply_to_ext_msg_id,attachment_names=excluded.attachment_names,mail_subject=excluded.mail_subject,updated_at_ms=excluded.updated_at_ms`, plugin, p.WorkspaceID, p.ConversationExtID, "pending:"+p.ClientMsgID, p.ClientMsgID, now, fmt.Sprintf("%020d:%020d", max(int64(0), now), 0), sanitizeMarkupText(p.TextMD), markup.PlainFallback, markup.JSON(), jsonString(data["mentions"]), jsonString(data["attachments"]), jsonString(data["mail_meta"]), p.ThreadRootID, p.ThreadBroadcast, p.ReplyToExtMsgID, strings.Join(attachmentNames, " "), mailSubject, now)
		return err
	})
	if err != nil {
		return SendResult{}, err
	}
	if existing.ExtMsgID != "" {
		// A committed shared row is only complete once its post-commit
		// archive work has landed: an earlier attempt whose hook failed
		// left a durable pending receipt, and this retry must drive it
		// (from current shared data) before reporting the same-id
		// success — without re-sending to the adapter.
		if err := s.reconcileCommittedMailArchive(ctx, plugin, p.WorkspaceID, p.ConversationExtID, existing.ExtMsgID); err != nil {
			return SendResult{}, err
		}
		return existing, nil
	}
	s.publish(plugin, "message.upsert", map[string]any{"client_msg_id": p.ClientMsgID, "delivery_state": "sending"})
	var result SendResult
	reconcileCtx := ctx
	if err = ctx.Err(); err != nil {
		// This attempt was never dispatched. Give the committed pending row
		// a bounded cleanup window even though its caller has gone away.
		var cancel context.CancelFunc
		reconcileCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
	} else {
		err = s.runtime.Call(ctx, plugin, MethodMsgSend, p, &result)
	}
	if err == nil && (result.ExtMsgID == "" || strings.HasPrefix(result.ExtMsgID, "pending:") || result.TsMs < 0 || len(result.SortKey) > 128 || result.ClientMsgID != "" && result.ClientMsgID != p.ClientMsgID) {
		err = invalid("invalid msg/send reply")
	}
	if result.ClientMsgID == "" {
		result.ClientMsgID = p.ClientMsgID
	}
	if err != nil {
		failure := err
		// An authoritative echo can commit even when the RPC response is lost.
		// It resolves the pending attempt, so do not announce a failed bubble.
		if msg, ok, lookupErr := s.CommittedMessage(reconcileCtx, plugin, p.WorkspaceID, p.ConversationExtID, p.ClientMsgID); lookupErr != nil {
			return result, errors.Join(failure, lookupErr)
		} else if ok {
			echo := SendResult{ExtMsgID: msg.ExtMsgID, TsMs: msg.TSMS, Seq: msg.Seq, SortKey: msg.SortKey, ClientMsgID: p.ClientMsgID}
			// The authoritative echo committed the shared row, but its
			// archive hook may have failed (which is one way the RPC
			// reply was lost). Do not report success while that work is
			// still pending; a same-id retry reconciles it. The row is
			// committed remotely, so it is never marked failed.
			if err := s.reconcileCommittedMailArchive(reconcileCtx, plugin, p.WorkspaceID, p.ConversationExtID, msg.ExtMsgID); err != nil {
				return echo, err
			}
			return echo, nil
		}
		var changed int64
		if updateErr := s.cache.WithTx(reconcileCtx, func(ctx context.Context, tx *sql.Tx) error {
			updated, e := tx.ExecContext(ctx, `UPDATE chat_messages SET delivery_state='failed',delivery_error=?,updated_at_ms=? WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND client_msg_id=? AND delivery_state!='committed'`, failure.Error(), s.opts.Now().UnixMilli(), plugin, p.WorkspaceID, p.ConversationExtID, p.ClientMsgID)
			changed = 0
			if e == nil {
				changed, e = updated.RowsAffected()
			}
			return e
		}); updateErr != nil {
			return result, errors.Join(failure, updateErr)
		}
		if changed > 0 {
			s.publish(plugin, "message.upsert", map[string]any{"client_msg_id": p.ClientMsgID, "delivery_state": "failed", "delivery_error": failure.Error()})
		}
		return result, failure
	}
	result.ClientMsgID = p.ClientMsgID
	data["ts_ms"] = result.TsMs
	data["seq"] = result.Seq
	if result.SortKey != "" {
		data["sort_key"] = result.SortKey
	}
	applied, err := s.cache.UpsertIf(ctx, plugin, wsext.CacheUpsertParams{Mode: wsext.CacheUpsertModeDelta, Records: []wsext.CacheUpsertRecord{record("chat.message", targetKey(MessageTarget{p.ConversationTarget, result.ExtMsgID}), data)}}, func(ctx context.Context, tx *sql.Tx) (bool, error) {
		var count int
		err := tx.QueryRowContext(ctx, `SELECT count(*) FROM chat_messages WHERE plugin_id=? AND workspace_ext_id=? AND conversation_ext_id=? AND client_msg_id=? AND delivery_state='committed'`, plugin, p.WorkspaceID, p.ConversationExtID, p.ClientMsgID).Scan(&count)
		return count == 0, err
	})
	if err == nil && len(applied.Rejected) > 0 {
		err = invalid(applied.Rejected[0].Message)
	}
	if err == nil && applied.Applied == 0 {
		// The predicate yielded to a concurrently committed echo, so
		// this call's hook phase archived nothing. The echo's own hook
		// may have failed after its commit; reconcile any pending
		// archive work for the authoritative committed row (not the RPC
		// reply's identity) before reporting success.
		target := result.ExtMsgID
		if msg, ok, lookupErr := s.CommittedMessage(ctx, plugin, p.WorkspaceID, p.ConversationExtID, p.ClientMsgID); lookupErr != nil {
			err = lookupErr
		} else {
			if ok {
				target = msg.ExtMsgID
			}
			err = s.reconcileCommittedMailArchive(ctx, plugin, p.WorkspaceID, p.ConversationExtID, target)
		}
	}
	return result, err
}
func jsonString(v any) string {
	if v == nil {
		return ""
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}
