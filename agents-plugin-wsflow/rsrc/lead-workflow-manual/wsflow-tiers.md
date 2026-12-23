### Choosing a tier

For `## Run` workers, `### Risk Rubric` and `## Run`'s table replace these tiers.

- A rendered playbook → the tier its render recommends, passed as returned;
  a role tier such as `ticket-worker:large` is valid there.
- Never prefix a role tier with a harness. Call `config.resolve_agent(tier)` only when spawn needs a model or harness; bundled launches may omit `tier`.
<!-- ws:full-only:start -->
- For exploration, use the configured `small` route or an external fixed tier; use `explore:medium` for broader work.
<!-- ws:full-only:end -->
