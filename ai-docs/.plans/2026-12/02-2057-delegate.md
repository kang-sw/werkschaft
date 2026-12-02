# Pre-CI Go failure fixes

Fix the two werk holder teardown failures within cmd/ws-mcp fixtures, the three wsagent cancellation/startup/snapshot races, and the wsreview partial-clone local-only failure. Investigate and fix the additional pinned-old-binary Linux heavy failure when straightforward. Do not edit internal/holderhub or internal/wsholdergo.

Read testing, performance, release-compatibility, and shipped-surface-boundary manuals. Preserve review watermark require and compatibility T0; add no persisted formats or API changes.

Verify focused macOS race tests five times, full wsreview, Windows vet, and native ThinkPad focused tests three times using an isolated bundle clone under TEMP/ws-win-fix-6go. Remove the remote scratch tree. Commit explicit changed paths and this plan on impl/develop/fix-pre-ci-go-6-failures with ws/git.commit.
