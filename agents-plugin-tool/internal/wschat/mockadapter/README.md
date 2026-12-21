# Deterministic chat adapter

`ws-ext-mock-chat` is a zero-network ws-ext/v1 JSON-RPC stdio adapter. Stdout
contains bounded NDJSON protocol frames only; CLI errors go to stderr.

```
ws-ext-mock-chat --scenario lv4-chat-mail --seed 42
```

Flags are `--scenario` (default `lv1-basic`), `--seed` (default `42`),
`--max-text-bytes`, `--max-attachments`, `--max-attachment-bytes`,
`--ephemeral-interval-ms` and `--delay-ms` (all default `0`). Zero size limits
mean unlimited. Negative limits and unknown scenarios are rejected. Every
advertised size limit is enforced on sends. Delays apply before each incoming
host method; the ephemeral interval repeats notifications after initial sync.

| Scenario | Behavior |
|---|---|
| lv1-basic | Minimal chat/DM, send and history |
| lv2-standard | Channels, directory, threads, quoted replies, edits, reactions, attachments |
| lv3-full-org | Adds org tree, presence, typing, read receipts and remote search |
| lv4-chat-mail | Adds Inbox, Sent, Drafts, Trash, Archive, Junk and project folders, HTML/attachment/backfill threads, `mail/*` triage RPCs and `host_capabilities`-negotiated `mail_archive_stream` staging (omitting >25 MiB fixtures on legacy hosts) |
| group-chat-only | DM and MPIM capabilities, MPIM room, no channels |
| fault-rate-limit | First send for each client_msg_id returns RATE_LIMITED with retry_after_ms=1; same-ID retry succeeds |
| fault-reauth | Sync stages challenge PNG, requests reauth, then two code submissions complete auth |
| fault-offline | Initial data remains cached; sync/now and sends return NETWORK_TRANSIENT |
| echo-race | Echo upsert commits before send response |
| ephemeral-burst | Each sync emits typing, presence and read_cursor_live with 1000ms TTL |
| blob-lazy | Rich image/file and attachment thumbnail refs resolve through prepare, write, commit |

All state is process memory. The seed selects stable fixture timestamps/text;
no wall clock enters records. IDs are exported constants: `WorkspaceID`,
`ConversationID`, `MessageID`, `UserID`, `ImageRef`, `ThumbnailRef`,
`AttachmentRef`. Seeded `lv4-chat-mail` folder IDs are `mock-inbox`,
`mock-sent`, `mock-drafts`, `mock-trash`, `mock-other`, `mock-archive`,
`mock-junk`, `mock-proj-atlas`, and `mock-proj-atlas-briefs`; custom folders
added by `mail/folder_create` or sends also live in mail state. Users/remote
search are deterministic single-page fixtures. Ordinary chat `history/fetch`
returns one older message and then an empty page. For `lv4-chat-mail` folders,
`history/fetch` serves stateful keyset-paged backfill (`mockhist1:` newest-first
for undelivered older mail, `mockhistnew1:` with `direction="newer"` for
pending streamed-send echoes), stages small regular payloads before upsert on
archive-enabled hosts, and omits delivered or deleted rows.

Sync start/now seeds once through acknowledged delta cache/upsert. Repeated
sync performs no cache writes. Ordinary chat and non-streamed mail sends echo
via `cache/upsert` before replying. Streamed mail sends (host-staged `path` and
`sha256` with no `blob_id`) verify and consume the file incrementally without
an immediate reverse upsert, leaving `PendingEcho` for `direction="newer"`
history or triage deltas and never storing or emitting the staging path.
Successful `client_msg_id` retries return the original ID without another
upsert. The fault-reauth challenges are `mock-auth-1` and `mock-auth-2`, accept
any nonempty code and share a host-staged challenge asset. Sync returns
AUTH_EXPIRED until authenticated. Legacy blob refs (including small mail
payloads staged pre-upsert on archive-enabled hosts) resolve locally, write
only to paths provided by `blob/prepare`, and supply SHA-256 and size on
`blob/commit`. When `lv4-chat-mail` negotiates `mail_archive_stream`, the
`mock:mail-large` fixture writes only to the path from
`mail/archive_blob_prepare`, calls `mail/archive_blob_commit` with
`blob_token` only (aborting on failure), and adopts the host-computed SHA-256,
size, and MIME from the commit result. Ephemeral delivery writes no adapter
files or SQLite records.

E2E subprocess helpers call
`Run(ctx context.Context, r io.Reader, w io.Writer, opts Options) error`.
The transport independently routes host responses while processing requests,
allowing reverse cache, blob and auth requests. Callers should supply closable
readers so cancellation can release a blocked read. CLI stdin is closable.
