# One-Shot Pool UI naming

Owner decision (1999)=a selects Korean `단발 작업 풀` and English `One-Shot Pool`.

1. Search dashboard templates, classic assets, frontend modules, locale catalogs, and settings manifests for user-facing pool terminology.
2. Replace English and Korean display names in the existing wsi18n keys used by popup titles, tooltips, and audit accessibility labels; preserve internal names and keys (T0 copy-only change). Update settings copy only where the targeted terminology occurs.
3. Add regression coverage for English and Korean server and client translations. Existing dashboard and frontend code already routes these surfaces through wsi18n.
4. Run affected i18n, dashboard ephemeral, settings catalog, and manifest tests plus ws-mcp build remotely on w5090; never run Go tests locally. Commit explicit paths on the assigned branch and report results.
