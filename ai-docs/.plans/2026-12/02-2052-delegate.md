# Related-topic compact popover

Implement owner decision (52)=a on impl/develop/wb-topic-ref-compact-popover.
Replace header related-topic pills with the existing dw compact icon and popover,
showing a badge only for two or more references. Preserve topic anchors, labels
and optional roles; localize the count summary. Reuse delegated popover events
and the server-rendered topic HTML used by live updates. Add zero/one/many
rendering coverage and verify whiteboard, collision and Windows vet checks.

Compatibility: T0, presentation only; no wire, store or MCP schema changes.
