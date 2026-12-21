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
`AttachmentRef`. Mail conversation IDs are `mock-inbox`, `mock-sent`,
`mock-drafts`, `mock-trash`, `mock-other`. Users/remote search are deterministic
single-page fixtures. History returns one older message and then an empty page.

Sync start/now seeds once through acknowledged delta cache/upsert. Repeated
sync performs no cache writes. All sends echo before replying, and successful
client_msg_id retries return the original ID without another upsert. The
fault-reauth challenges are `mock-auth-1` and `mock-auth-2`, accept any nonempty
code and share a host-staged challenge asset. Sync returns AUTH_EXPIRED until
authenticated. Blob refs resolve locally; files are written only to paths
provided by the host's blob/prepare, and SHA-256 is supplied on commit.
Ephemeral delivery writes no adapter files or SQLite records.

E2E subprocess helpers call
`Run(ctx context.Context, r io.Reader, w io.Writer, opts Options) error`.
The transport independently routes host responses while processing requests,
allowing reverse cache, blob and auth requests. Callers should supply closable
readers so cancellation can release a blocked read. CLI stdin is closable.
