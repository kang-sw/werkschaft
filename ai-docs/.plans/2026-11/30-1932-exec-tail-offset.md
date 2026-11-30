# Exec tail retained-output reads

Implement owner-confirmed Fix A on `impl/develop/exec-tail-offset`.

- Add an owned `Hosted.ReadSlice` using the existing combined output ring.
- Add optional `exec.tail.from_byte` for forward reads; omission keeps trailing reads.
- Keep the default at 4096 bytes and allow explicit reads through 65536 bytes.
- Preserve 4096-byte notices, launch/stop replies, recovery previews, and stored terminal tails.
- Add actionable paging hints and focused execjob/MCP tests, including eviction and restart restoration.
- Run Go vet/tests exclusively on w5090, commit the implementation, and report evidence to the parent without merging or releasing this worktree.

Compatibility: T0 transparent; optional argument and larger explicit reads, unchanged completion-notice grammar and persistence.
