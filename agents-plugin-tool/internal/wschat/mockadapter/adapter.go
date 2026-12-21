// Package mockadapter provides a deterministic, network-free ws-ext/v1 peer.
package mockadapter

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsext"
)

const (
	WorkspaceID    = "mock-workspace"
	ConversationID = "mock-general"
	MessageID      = "mock-message-1"
	UserID         = "mock-user"
	ImageRef       = "mock:image"
	ThumbnailRef   = "mock:thumbnail"
	AttachmentRef  = "mock:attachment"
)

// Options controls reproducible fixture contents and optional wire latency.
// Zero values select lv1-basic and unlimited message sizes; the CLI seed defaults to 42.
type Options struct {
	Scenario            string
	Seed                int64
	MaxTextBytes        int
	MaxAttachments      int
	MaxAttachmentBytes  int64
	EphemeralIntervalMS int
	DelayMS             int
}

var Scenarios = []string{"lv1-basic", "lv2-standard", "lv3-full-org", "lv4-chat-mail", "group-chat-only", "fault-rate-limit", "fault-reauth", "fault-offline", "echo-race", "ephemeral-burst", "blob-lazy"}

// Validate rejects unknown scenarios and negative limits before starting IO.
func (o Options) Validate() error {
	if o.Scenario != "" {
		found := false
		for _, s := range Scenarios {
			found = found || s == o.Scenario
		}
		if !found {
			return fmt.Errorf("unknown scenario %q", o.Scenario)
		}
	}
	if o.MaxTextBytes < 0 || o.MaxAttachments < 0 || o.MaxAttachmentBytes < 0 || o.EphemeralIntervalMS < 0 || o.DelayMS < 0 {
		return errors.New("limits and delays must be nonnegative")
	}
	return nil
}

type object = map[string]any
type frame struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *wsext.RPCError `json:"error,omitempty"`
}
type peer struct {
	ctx           context.Context
	opts          Options
	w             io.Writer
	writeMu       sync.Mutex
	mu            sync.Mutex
	pending       map[string]chan frame
	next          int
	requests      chan frame
	readErr       chan error
	seeded        bool
	authenticated bool
	authStep      int
	challengeBlob string
	seq           int64
	sent          map[string]object
	attempts      map[string]bool
	caps          []string
	hostCaps      []string
	mail          *mailState
}

// Run serves a bidirectional NDJSON connection. Host responses are read while
// requests execute, so reverse cache/blob/auth RPCs cannot deadlock the host.
// Cancellation closes r when it is an io.Closer; callers own other readers.
func Run(ctx context.Context, r io.Reader, w io.Writer, opts Options) error {
	if err := opts.Validate(); err != nil {
		return err
	}
	if opts.Scenario == "" {
		opts.Scenario = "lv1-basic"
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p := &peer{ctx: ctx, opts: opts, w: w, pending: map[string]chan frame{}, requests: make(chan frame, 64), readErr: make(chan error, 1), sent: map[string]object{}, attempts: map[string]bool{}, authenticated: opts.Scenario != "fault-reauth"}
	p.caps = capabilities(opts.Scenario)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			if c, ok := r.(io.Closer); ok {
				_ = c.Close()
			}
		case <-done:
		}
	}()
	go p.read(r)
	var ticker *time.Ticker
	var ticks <-chan time.Time
	if opts.EphemeralIntervalMS > 0 {
		ticker = time.NewTicker(time.Duration(opts.EphemeralIntervalMS) * time.Millisecond)
		defer ticker.Stop()
		ticks = ticker.C
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-p.readErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case <-ticks:
			if p.seeded {
				if err := p.ephemeral(); err != nil {
					return err
				}
			}
		case f := <-p.requests:
			result, err := p.handle(f)
			if len(f.ID) > 0 {
				if e := p.reply(f.ID, result, err); e != nil {
					return e
				}
			}
			if f.Method == wsext.MethodExtShutdown {
				return nil
			}
		}
	}
}
func (p *peer) read(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), wsext.MaxFrameBytes+1)
	for scanner.Scan() {
		if len(scanner.Bytes()) > wsext.MaxFrameBytes {
			p.readErr <- wsext.ErrFrameTooLarge
			return
		}
		var f frame
		if err := json.Unmarshal(scanner.Bytes(), &f); err != nil {
			_ = p.reply(json.RawMessage("null"), nil, &wsext.RPCError{Code: -32700, Message: "invalid JSON"})
			continue
		}
		if f.JSONRPC != "2.0" {
			_ = p.reply(f.ID, nil, &wsext.RPCError{Code: -32600, Message: "jsonrpc must be 2.0"})
			continue
		}
		if f.Method != "" {
			select {
			case p.requests <- f:
			case <-p.ctx.Done():
				return
			}
		} else {
			p.mu.Lock()
			ch := p.pending[string(f.ID)]
			p.mu.Unlock()
			if ch != nil {
				select {
				case ch <- f:
				case <-p.ctx.Done():
					return
				}
			}
		}
	}
	err := scanner.Err()
	if err == nil {
		err = io.EOF
	}
	p.readErr <- err
}
func (p *peer) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) > wsext.MaxFrameBytes {
		return wsext.ErrFrameTooLarge
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	b = append(b, '\n')
	n, err := p.w.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	return err
}
func (p *peer) reply(id json.RawMessage, result any, err error) error {
	v := object{"jsonrpc": "2.0", "id": id}
	if err != nil {
		var rpc *wsext.RPCError
		if !errors.As(err, &rpc) {
			rpc = &wsext.RPCError{Code: -32603, Message: err.Error()}
		}
		v["error"] = rpc
	} else {
		if result == nil {
			result = object{}
		}
		v["result"] = result
	}
	return p.write(v)
}
func (p *peer) call(method string, params any, out any) error {
	p.mu.Lock()
	p.next++
	id := fmt.Sprintf("mock-%d", p.next)
	ch := make(chan frame, 1)
	key := fmt.Sprintf("%q", id)
	p.pending[key] = ch
	p.mu.Unlock()
	defer func() { p.mu.Lock(); delete(p.pending, key); p.mu.Unlock() }()
	if err := p.write(object{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return err
	}
	select {
	case <-p.ctx.Done():
		return p.ctx.Err()
	case err := <-p.readErr:
		p.readErr <- err
		return err
	case f := <-ch:
		if f.Error != nil {
			return f.Error
		}
		if out != nil {
			return json.Unmarshal(f.Result, out)
		}
		return nil
	}
}
func (p *peer) notify(method string, params any) error {
	return p.write(object{"jsonrpc": "2.0", "method": method, "params": params})
}
func domainError(code string) error {
	d := object{"code": code}
	if code == "RATE_LIMITED" {
		d["retry_after_ms"] = 1
	}
	if code == "AUTH_EXPIRED" {
		d["reauth_required"] = true
	}
	b, _ := json.Marshal(d)
	return &wsext.RPCError{Code: -32000, Message: code, Data: b}
}
func capabilities(s string) []string {
	base := "chat dm send sync_push sync_backfill"
	if s != "lv1-basic" {
		base += " mpim open_dm member_roster user_directory threads quoted_replies edit delete reactions mentions attachments_in attachments_out rich_ext_tags"
	}
	if s != "lv1-basic" && s != "group-chat-only" {
		base += " channels"
	}
	if s != "lv1-basic" && s != "lv2-standard" && s != "group-chat-only" {
		base += " org_tree presence typing read_receipts thread_broadcast pin search_remote"
	}
	if s == "lv4-chat-mail" {
		base += " mail mail_triage mail_folders mail_html mail_archive_stream"
	}
	if s == "fault-reauth" {
		base += " interactive_auth"
	}
	return strings.Fields(base)
}
func (p *peer) has(cap string) bool {
	for _, c := range p.caps {
		if c == cap {
			return true
		}
	}
	return false
}
func (p *peer) timestamp() int64 { return 1800000000000 + p.opts.Seed*1000 }
func record(typ string, key, data object) wsext.CacheUpsertRecord {
	return wsext.CacheUpsertRecord{Type: typ, Key: key, Data: data}
}
func convKey(id string) object { return object{"workspace_id": WorkspaceID, "conv_id": id} }
func msgKey(conv, id string) object {
	return object{"workspace_id": WorkspaceID, "conv_id": conv, "ext_msg_id": id}
}
func (p *peer) upsert(rs ...wsext.CacheUpsertRecord) error {
	var out wsext.CacheUpsertResult
	if err := p.call("cache/upsert", wsext.CacheUpsertParams{Mode: "delta", Records: rs}, &out); err != nil {
		return err
	}
	if len(out.Rejected) > 0 {
		return fmt.Errorf("host rejected fixture: %v", out.Rejected)
	}
	return nil
}
func (p *peer) seed() error {
	if p.seeded {
		return nil
	}
	kind := "dm"
	if p.has("channels") {
		kind = "channel_public"
	}
	if p.opts.Scenario == "group-chat-only" {
		kind = "mpim"
	}
	rs := []wsext.CacheUpsertRecord{
		record("chat.workspace", object{"workspace_id": WorkspaceID}, object{"display_name": "Mock Workspace"}),
		record("chat.conversation", convKey(ConversationID), object{"kind": kind, "display_name": "Mock General", "member_count": 2, "unread_count": 1, "last_activity_ts_ms": p.timestamp()}),
		record("chat.user", object{"workspace_id": WorkspaceID, "ext_user_id": UserID}, object{"display_name": "Mock User", "handle": "mock", "department": "Engineering", "org_node_ext_id": "mock-org", "is_self": true}),
	}
	if p.has("org_tree") {
		rs = append(rs, record("chat.org_node", object{"workspace_id": WorkspaceID, "org_node_ext_id": "mock-org"}, object{"display_name": "Engineering", "sort_order": 0, "member_count": 1}))
	}
	text := "Deterministic mock message seed " + fmt.Sprint(p.opts.Seed)
	data := object{"ts_ms": p.timestamp(), "seq": 1, "msg_kind": "user", "sender_ext_id": UserID, "text_md": text}
	if p.has("rich_ext_tags") {
		data["text_md"] = text + ` <wsext:image ref="mock:image" alt="Mock image"/> <wsext:file ref="mock:attachment" name="fixture.txt"/>`
		data["attachments"] = []any{object{"ext_ref": AttachmentRef, "filename": "fixture.txt", "mime": "text/plain", "size_bytes": len("mock attachment\n"), "thumb_ext_ref": ThumbnailRef}}
	}
	rs = append(rs, record("chat.message", msgKey(ConversationID, MessageID), data))
	var mailDelivered []*mailMessageState
	if p.has("mail") {
		if p.mail == nil {
			p.mail = newMailState(p.timestamp(), p.opts.Seed)
		}
		// Oversized regular payloads are committed through the scoped
		// archive staging path before any record references them, and
		// only when the host negotiated mail_archive_stream. Legacy
		// hosts never receive staging calls; the large fixture is then
		// simply not part of the seeded mailbox.
		for _, msg := range p.mail.msgs {
			if msg.Delivered || msg.Deleted || msg.HistoryOnly || !msg.requiresStream() || !p.hostHasStream() {
				continue
			}
			for i := range msg.Attachments {
				if msg.Attachments[i].RequiresStream {
					if err := p.stageLargeMailAttachment(msg.ID, &msg.Attachments[i]); err != nil {
						return err
					}
				}
			}
		}
		// Regular small payloads are likewise staged before the seed
		// upsert on archive-enabled hosts: the mail archive import
		// fails on uncached ext_ref-only attachments, so the record
		// must expose the staged BlobID instead of the lazy ref.
		// Legacy hosts keep lazy refs (no staging), and a staging
		// failure leaves seeded/Delivered untouched so the next sync
		// retries the whole seed.
		for _, msg := range p.mail.msgs {
			if msg.Delivered || msg.Deleted || msg.HistoryOnly || msg.PendingEcho {
				continue
			}
			if err := p.stageRegularMailAttachments(msg); err != nil {
				return err
			}
		}
		rs = append(rs, record("chat.user", object{"workspace_id": WorkspaceID, "ext_user_id": colleagueUserID}, object{"display_name": "Riley Chen", "handle": "riley", "email": "riley.chen@example.invalid", "department": "Program Management", "is_self": false}))
		for _, folder := range p.mail.folders {
			rs = append(rs, folderRecord(folder))
		}
		for _, msg := range p.mail.msgs {
			if msg.Delivered || msg.Deleted || msg.HistoryOnly || msg.PendingEcho {
				continue
			}
			if msg.requiresStream() && !p.hostHasStream() {
				continue
			}
			rs = append(rs, mailMessageRecord(msg))
			mailDelivered = append(mailDelivered, msg)
		}
	}
	if err := p.upsert(rs...); err != nil {
		return err
	}
	for _, msg := range mailDelivered {
		msg.Delivered = true
	}
	p.seeded = true
	return nil
}
func (p *peer) ephemeral() error {
	for _, k := range []string{"typing", "presence", "read_cursor_live"} {
		cap := k
		if k == "read_cursor_live" {
			cap = "read_receipts"
		}
		if !p.has(cap) {
			continue
		}
		if err := p.notify("event/ephemeral", wsext.EphemeralEventParams{Kind: k, WorkspaceID: WorkspaceID, ConvID: ConversationID, ExtUserID: UserID, TTLMs: 1000, Data: object{"active": true, "status": "online", "up_to_ext_msg_id": MessageID, "up_to_ts_ms": p.timestamp()}}); err != nil {
			return err
		}
	}
	return nil
}
func (p *peer) blob(ref, purpose string) (string, error) {
	var data []byte
	mime := "image/png"
	name := "mock.png"
	switch ref {
	case ImageRef, ThumbnailRef, "mock:challenge":
		data, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=")
	case AttachmentRef:
		data = []byte("mock attachment\n")
		mime = "text/plain"
		name = "fixture.txt"
	case smallReportRef:
		data = mockSmallMailAttachmentBytes(p.opts.Seed)
		mime = "text/plain"
		name = "q3-operations-report.txt"
	case smallOlderRef:
		data = mockOlderMailAttachmentBytes(p.opts.Seed)
		mime = "text/plain"
		name = "prior-week-notes.txt"
	case largeRef:
		return "", errMailStreamUpgrade
	default:
		return "", &wsext.RPCError{Code: -32602, Message: "unknown mock blob ref"}
	}
	var prepared wsext.BlobPrepareResult
	if err := p.call("blob/prepare", wsext.BlobPrepareParams{ExtRef: ref, Purpose: purpose, Mime: mime, Filename: name, SizeHint: int64(len(data))}, &prepared); err != nil {
		return "", err
	}
	abort := func() { _ = p.call("blob/abort", wsext.BlobAbortParams{BlobToken: prepared.BlobToken}, nil) }
	if int64(len(data)) > prepared.MaxSizeBytes {
		abort()
		return "", errors.New("blob exceeds staging limit")
	}
	if err := os.WriteFile(prepared.Path, data, 0600); err != nil {
		abort()
		return "", err
	}
	sum := sha256.Sum256(data)
	var committed wsext.BlobCommitResult
	if err := p.call("blob/commit", wsext.BlobCommitParams{BlobToken: prepared.BlobToken, SHA256: hex.EncodeToString(sum[:]), SizeBytes: int64(len(data))}, &committed); err != nil {
		abort()
		return "", err
	}
	return committed.BlobID, nil
}
func (p *peer) challenge() object {
	return object{"status": "challenge", "challenge_id": fmt.Sprintf("mock-auth-%d", p.authStep), "challenge_asset_blob_id": p.challengeBlob, "fields_schema": []any{object{"key": "code", "type": "secret", "required": true}}, "message": "Enter any nonempty mock code"}
}
func str(m object, k string) string { s, _ := m[k].(string); return s }
func (p *peer) handle(f frame) (any, error) {
	if p.opts.DelayMS > 0 {
		timer := time.NewTimer(time.Duration(p.opts.DelayMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-p.ctx.Done():
			return nil, p.ctx.Err()
		}
	}
	m := object{}
	if len(f.Params) > 0 {
		if err := json.Unmarshal(f.Params, &m); err != nil {
			return nil, &wsext.RPCError{Code: -32602, Message: "invalid params"}
		}
	}
	switch f.Method {
	case "ext/initialize":
		if str(m, "protocol") != wsext.ProtocolV1 {
			return nil, &wsext.RPCError{Code: -32602, Message: "unsupported protocol"}
		}
		// Host capabilities are additive: hosts that omit host_capabilities
		// (or omit mail_archive_stream) simply never receive staging calls.
		p.hostCaps = nil
		if list, ok := m["host_capabilities"].([]any); ok {
			for _, item := range list {
				if name, ok := item.(string); ok && name != "" {
					p.hostCaps = append(p.hostCaps, name)
				}
			}
		}
		auth := "authenticated"
		if !p.authenticated {
			auth = "reauth_required"
		}
		return wsext.InitializeResult{Protocol: wsext.ProtocolV1, Capabilities: p.caps, AuthState: auth, Limits: wsext.AdapterLimits{MaxTextBytes: p.opts.MaxTextBytes, MaxAttachmentsPerMsg: p.opts.MaxAttachments, MaxAttachmentBytes: p.opts.MaxAttachmentBytes}}, nil
	case "ext/ping", "ext/shutdown", "sync/stop":
		return object{}, nil
	case "ext/test_connection":
		return wsext.TestConnectionResult{OK: p.authenticated && p.opts.Scenario != "fault-offline", State: func() string {
			if !p.authenticated {
				return "reauth_required"
			}
			if p.opts.Scenario == "fault-offline" {
				return "error"
			}
			return "connected"
		}()}, nil
	case "auth/submit":
		if str(m, "challenge_id") != fmt.Sprintf("mock-auth-%d", p.authStep) {
			return nil, &wsext.RPCError{Code: -32602, Message: "challenge mismatch"}
		}
		if str(m, "action") == "cancel" {
			return object{"status": "failed", "message": "cancelled"}, nil
		}
		values, _ := m["values"].(map[string]any)
		valid := false
		for _, v := range values {
			if s, ok := v.(string); ok && s != "" {
				valid = true
			}
		}
		if !valid {
			return p.challenge(), nil
		}
		p.authStep++
		if p.authStep == 2 {
			return p.challenge(), nil
		}
		p.authenticated = true
		if err := p.call("auth/session_save", object{"runtime_session": object{"authenticated": true}}, nil); err != nil {
			return nil, err
		}
		return object{"status": "authenticated"}, nil
	case "sync/start", "sync/now":
		if err := p.seed(); err != nil {
			return nil, err
		}
		if !p.authenticated {
			if p.authStep == 0 {
				p.authStep = 1
				id, err := p.blob("mock:challenge", "challenge")
				if err != nil {
					return nil, err
				}
				p.challengeBlob = id
				if err = p.call("auth/reauth_required", p.challenge(), nil); err != nil {
					return nil, err
				}
			}
			return nil, domainError("AUTH_EXPIRED")
		}
		if p.opts.Scenario == "ephemeral-burst" {
			if err := p.ephemeral(); err != nil {
				return nil, err
			}
		}
		if p.opts.Scenario == "fault-offline" && f.Method == "sync/now" {
			return nil, domainError("NETWORK_TRANSIENT")
		}
		return object{}, nil
	case "blob/fetch":
		id, err := p.blob(str(m, "ext_ref"), str(m, "purpose"))
		return object{"blob_id": id}, err
	case "history/fetch":
		if p.has("mail") {
			if err := p.seed(); err != nil {
				return nil, err
			}
			if p.mail != nil && p.mail.folder(str(m, "conversation_ext_id")) != nil {
				return p.mailHistory(m)
			}
		}
		if str(m, "cursor") != "" {
			return object{"next_cursor": nil, "fetched": 0}, nil
		}
		id := "mock-history-1"
		conv := str(m, "conversation_ext_id")
		err := p.upsert(record("chat.message", msgKey(conv, id), object{"ts_ms": p.timestamp() - 1000, "text_md": "Older deterministic history", "sender_ext_id": UserID}))
		return object{"next_cursor": "mock-end", "fetched": 1}, err
	case methodMailMarkRead, methodMailStar, methodMailMove, methodMailDelete, methodMailSpam,
		methodMailFolderCreate, methodMailFolderEmpty:
		return p.mailRPC(f.Method, f.Params)
	}
	return p.chat(f.Method, m)
}
func (p *peer) chat(method string, m object) (any, error) {
	gate := map[string]string{"msg/send": "send", "msg/edit": "edit", "msg/delete": "delete", "msg/react": "reactions", "msg/mark_read": "read_receipts", "users/search": "user_directory", "org/tree": "org_tree", "conversation/members": "member_roster", "conversation/open_dm": "open_dm", "search/remote": "search_remote"}[method]
	if gate != "" && !p.has(gate) {
		return nil, &wsext.RPCError{Code: -32601, Message: "unsupported capability " + gate}
	}
	conv := str(m, "conversation_ext_id")
	id := str(m, "ext_msg_id")
	switch method {
	case "msg/send":
		if !p.authenticated {
			return nil, domainError("AUTH_EXPIRED")
		}
		if p.opts.Scenario == "fault-offline" {
			return nil, domainError("NETWORK_TRANSIENT")
		}
		client := str(m, "client_msg_id")
		if client == "" {
			return nil, &wsext.RPCError{Code: -32602, Message: "client_msg_id required"}
		}
		if old := p.sent[client]; old != nil {
			return old, nil
		}
		text := str(m, "text_md")
		attachments, _ := m["attachments"].([]any)
		if p.opts.MaxTextBytes > 0 && len(text) > p.opts.MaxTextBytes {
			return nil, domainError("MESSAGE_TOO_LONG")
		}
		if p.opts.MaxAttachments > 0 && len(attachments) > p.opts.MaxAttachments {
			return nil, domainError("ATTACHMENT_TOO_LARGE")
		}
		for _, a := range attachments {
			v, _ := a.(map[string]any)
			size, _ := v["size_bytes"].(float64)
			if p.opts.MaxAttachmentBytes > 0 && size > float64(p.opts.MaxAttachmentBytes) {
				return nil, domainError("ATTACHMENT_TOO_LARGE")
			}
		}
		if text == "" && len(attachments) == 0 {
			return nil, &wsext.RPCError{Code: -32602, Message: "text or attachment required"}
		}
		if p.opts.Scenario == "fault-rate-limit" && !p.attempts[client] {
			p.attempts[client] = true
			return nil, domainError("RATE_LIMITED")
		}
		p.seq++
		id = fmt.Sprintf("mock-sent-%d", p.seq)
		ts := p.timestamp() + p.seq
		result := object{"ext_msg_id": id, "client_msg_id": client, "ts_ms": ts, "seq": p.seq}
		// Streamed mail attachments arrive as SHA-256 + host-staged Path
		// with no BlobID. Consume the bytes incrementally, verify hash and
		// size, and commit the result in demo state without an immediate
		// reverse upsert: the host Send performs the authoritative upsert
		// itself under its per-Send attachment authorization. The staging
		// path is never stored or emitted. Chat sends keep the immediate
		// echo below unchanged.
		streamedAttachments, streamed, serr := p.streamedSendAttachments(attachments)
		if serr != nil {
			return nil, serr
		}
		if streamed {
			msg := &mailMessageState{ID: id, FolderID: conv, TS: ts, Seq: p.seq, SenderID: UserID, Text: text,
				ThreadRootID: str(m, "thread_root_id"), InReplyTo: str(m, "reply_to_ext_msg_id"),
				PendingEcho: true, Attachments: streamedAttachments}
			applySendMailMeta(msg, m)
			p.commitSentMailMessage(msg)
			p.sent[client] = result
			return result, nil
		}
		data := object{"client_msg_id": client, "ts_ms": ts, "seq": p.seq, "sender_ext_id": UserID, "text_md": text}
		for _, key := range []string{"thread_root_id", "thread_broadcast", "reply_to_ext_msg_id", "mentions", "mail_meta"} {
			if v, ok := m[key]; ok {
				data[key] = v
			}
		}
		// Ordinary sends to a mail folder also commit to demo mail
		// state (after the immediate upsert below is acknowledged) so
		// later triage and history treat them like seeded records, not
		// only streamed sends. Chat conversations are untouched.
		var mailMsg *mailMessageState
		if p.has("mail") && (isKnownMailFolderID(conv) || (p.mail != nil && p.mail.folder(conv) != nil)) {
			mailMsg = &mailMessageState{ID: id, FolderID: conv, TS: ts, Seq: p.seq, SenderID: UserID, Text: text,
				ThreadRootID: str(m, "thread_root_id"), InReplyTo: str(m, "reply_to_ext_msg_id"), Delivered: true}
			applySendMailMeta(mailMsg, m)
		}
		if len(attachments) > 0 {
			out := []any{}
			for _, a := range attachments {
				v := a.(map[string]any)
				out = append(out, object{"ext_ref": "blob:" + str(v, "blob_id"), "blob_id": str(v, "blob_id"), "filename": str(v, "filename"), "mime": str(v, "mime"), "size_bytes": v["size_bytes"]})
				if mailMsg != nil {
					sizeF, _ := v["size_bytes"].(float64)
					att := mailAttachmentState{Filename: str(v, "filename"), MIME: str(v, "mime"), SizeBytes: int64(sizeF), BlobID: str(v, "blob_id")}
					if att.BlobID != "" {
						att.ExtRef = "blob:" + att.BlobID
					}
					mailMsg.Attachments = append(mailMsg.Attachments, att)
				}
			}
			data["attachments"] = out
		}
		// Commit and await host acknowledgement before replying. In echo-race this
		// deliberately exercises the optimistic-row merge before the send RPC ends.
		if err := p.upsert(record("chat.message", msgKey(conv, id), data)); err != nil {
			return nil, err
		}
		if mailMsg != nil {
			p.commitSentMailMessage(mailMsg)
		}
		p.sent[client] = result
		return result, nil
	case "msg/edit":
		return object{"ext_msg_id": id, "edited_ts_ms": p.timestamp() + 10}, p.upsert(record("chat.message", msgKey(conv, id), object{"text_md": str(m, "text_md"), "edited_ts_ms": p.timestamp() + 10}))
	case "msg/delete":
		return object{"ext_msg_id": id, "deleted_at_ms": p.timestamp() + 20}, p.upsert(record("chat.message", msgKey(conv, id), object{"deleted_at_ms": p.timestamp() + 20}))
	case "msg/react":
		reactions := []any{}
		if str(m, "action") != "remove" {
			reactions = append(reactions, object{"emoji": str(m, "emoji"), "count": 1, "reacted_by_self": true})
		}
		return object{"ext_msg_id": id, "reactions": reactions}, p.upsert(record("chat.message", msgKey(conv, id), object{"reactions": reactions}))
	case "msg/mark_read":
		return object{"last_read_ext_msg_id": m["up_to_ext_msg_id"], "last_read_ts_ms": m["up_to_ts_ms"], "unread_count": 0, "unread_mention_count": 0}, nil
	case "users/get", "users/search":
		user := object{"workspace_id": WorkspaceID, "ext_user_id": UserID, "display_name": "Mock User", "handle": "mock", "department": "Engineering", "org_node_ext_id": "mock-org", "is_self": true}
		users := []any{user}
		missing := []any{}
		if method == "users/search" {
			q := strings.ToLower(str(m, "query"))
			if !strings.Contains("mock user engineering", q) {
				users = []any{}
			}
		} else if ids, ok := m["ext_user_ids"].([]any); ok {
			users = []any{}
			for _, v := range ids {
				if v == UserID {
					users = append(users, user)
				} else {
					missing = append(missing, v)
				}
			}
		}
		return object{"users": users, "missing_ids": missing, "next_cursor": nil}, nil
	case "org/tree":
		return object{"nodes": []any{object{"workspace_id": WorkspaceID, "org_node_ext_id": "mock-org", "display_name": "Engineering", "member_count": 1, "sort_order": 0}}, "snapshot": true}, nil
	case "conversation/members":
		return object{"members": []any{object{"ext_user_id": UserID, "role": "member", "joined_at_ms": p.timestamp()}}, "total_count": 1, "next_cursor": nil}, nil
	case "conversation/open_dm":
		c := object{"workspace_id": WorkspaceID, "conv_id": "mock-dm", "kind": "dm", "display_name": "Mock DM", "member_count": 2, "last_activity_ts_ms": p.timestamp()}
		return object{"conversation": c}, p.upsert(record("chat.conversation", convKey("mock-dm"), object{"kind": "dm", "display_name": "Mock DM", "member_count": 2}))
	case "search/remote":
		return object{"hits": []any{object{"workspace_id": WorkspaceID, "conv_id": ConversationID, "ext_msg_id": MessageID, "ts_ms": p.timestamp(), "sender_ext_id": UserID, "snippet": "Deterministic mock message"}}, "next_cursor": nil}, nil
	default:
		return nil, &wsext.RPCError{Code: -32601, Message: "method not found"}
	}
}
