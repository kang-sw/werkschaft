# Backend Performance Hotfix A

Implement on `impl/develop/perf-wsremote-subtree-rail-hotfix`; internal T0 optimization only. Preserve wire formats, persistent schemas, task counts and peer reconnect behavior. Protected parallel-owned files remain untouched.

1. Map directory notifications and subtree consumers; share a revisioned RAM directory between Bridge and MeshEngine, coalesce wakes and suppress unchanged turn/task notifications.
2. Add a presentation-free descendant ID query preserving historical ancestry where active hosted work requires it; use it for remote task counts and memoized rail exec aggregation. Read hosted job ownership once per directory projection.
3. Cache parallel-worktree-mode metadata for warm rail renders with bounded expiry and configuration invalidation.
4. Add focused correctness and allocation/count regressions. Run targeted remote tests while iterating, then a final affected non-browser race gate and Windows vet on w5090 using sys_lock; read complete output.
5. Commit explicit implementation/test paths and this unchanged plan with AI Context. Do not merge, push or release.
