### Choosing a tier

- Rendered playbooks use the tier returned at render time.
- Never prefix a role tier with a harness. Call `{{.McpNamespace}}/config.resolve_agent(tier)` only when spawn needs a model or harness. Bundled launches may omit `tier`.
<!-- ws:full-only:start -->
- For exploration, use the configured `small` route or a fixed external tier. Use `explore:medium` for broader work.
<!-- ws:full-only:end -->

Use the tier table below.
