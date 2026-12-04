# Phase 4 implementation plan

Implement ticket 261127-feat-ws-pluggable-chat-mail-client Phase 4 as authorized by owner (57)=a. Keep T0 ws-ext/v1 compatibility and the existing host implementation unchanged.

1. Add a deterministic zero-network Go simulator and CLI with eleven scenarios and the specified flags. Simulator state is memory-only; blob staging reuses host Type 5 storage.
2. Add a stdlib Python 3.10+ SDK, downstream-clean installable marketplace template, and protocol unit tests.
3. Add real supervisor/dashboard integration tests for scenarios, projection/search, auth, blobs, ephemeral events, echo ordering and proposals, plus Python template smoke coverage.
4. Run targeted iteration on w5090, then race integration, timer ratchet, package check and Windows cross-build. Do not run local Go builds/tests.
5. Commit explicit implementation paths and this unchanged plan via ws/git.commit on impl/develop/chat-mail-p4. Append Phase 4 Result with final code SHA, verify ticket, and commit ticket. Confirm LF, clean status, diff check and read-only merge-tree against develop.

Parallel ownership: Python SDK path; mockadapter and CLI paths; new dashboard/supervisor test files. No changes to excluded supervisor, transport, cache, mutations, projection, daemon_curl or extension_host files. Do not merge, push, move the ticket or release the checkout.
