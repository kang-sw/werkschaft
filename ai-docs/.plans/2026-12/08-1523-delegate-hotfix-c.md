# Backend Performance Hotfix C

Implement three independent T0 internal optimizations on `impl/develop/perf-discard-sweep-snapshot-mini-hotfix`.

1. Census: use authoritative SQLite and memory records in metadata mode; skip non-agent registration folders; use single-shot legacy reads and retain fail-closed orphan protection.
2. Snapshot: check disk throttle before projection/serialization, retain RAM publication and forced/close/coverage guarantees, and serialize each written payload once. Add focused regression coverage.
3. Mini catalog: coalesce changed agent IDs, inspect open top-level leads, and refresh unique workspace/backend pairs without reconstructing closed history. Add focused regression coverage with 500+ closed agents.
4. Run the user-specified race tests and Windows vet on w5090 through the remote lock; inspect complete output and fix in-scope failures. Commit implementation, tests, and this unchanged plan with AI Context, without coauthor trailer. Do not merge, push, or release.

Do not edit exec_lifecycle.go or wsremote, wsdashboard, wsconvidx, or wsauditstore. No local Windows Go tests.
