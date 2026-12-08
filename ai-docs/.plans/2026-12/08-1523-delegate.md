# Backend Performance Hotfix B

Implement a daemon-owned single worker with a bounded coalescing session queue. Reuse the existing ring watermark fingerprint before decoding retained records, caching only successful reconciliations with bounded memory. Preserve authoritative retention and retry on errors or cancellation. Inspect store invariants before deciding whether additional SQL optimization is safe.

Add focused queue, generation, retry and cancellation tests. Run the requested race suites and Windows vet on w5090 only. Commit this plan unchanged with the implementation on the assigned branch; do not merge, push or release. T0: no schema or wire changes.
