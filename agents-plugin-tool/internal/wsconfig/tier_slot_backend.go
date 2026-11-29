package wsconfig

import "fmt"

// A harness's agents.tier bucket (claude, codex, agy, werk, pi-rpc) is that
// harness's own slot: agent.spawn launches the slot on the harness and passes
// it the slot's model, so a stored backend naming another harness could only
// ever be reported (config.resolve_agent, agent.tiers), never launched. Writes
// therefore refuse it and point at agent.tier_routing, the graph that routes a
// tier to another harness. The "default" bucket is not a harness's own slot
// and keeps its free-form backend; the retired "pi" bucket (an alias of werk)
// keeps its legacy model-based backend inference untouched.

// ownsSlot reports whether key is a harness's own bucket under these rules.
func ownsSlot(key string) bool { return key != "default" && key != "pi" }

// slotBackendMatches reports whether backend names the harness that runs the
// bucket key.
func slotBackendMatches(key, backend string) bool {
	if !ownsSlot(key) {
		return true
	}
	return normalizedHarness(backend) == key
}

// ownSlotBackend is the backend a harness-local resolution reports: when the
// bucket that answered for harness is harness's own (source is the resolver's
// bucket key), the slot runs on that harness whatever backend the stored
// mapping carries, so config.resolve_agent never names a backend agent.spawn
// would not launch. A fallback bucket (default, codex, the legacy seed) keeps
// its stored backend: it is a cross-harness answer reported through
// resolved_from, not the harness's slot.
func ownSlotBackend(harness, source string) (string, bool) {
	own := normalizedHarness(harness)
	if own == "" || source != own || !ownsSlot(own) {
		return "", false
	}
	return own, true
}

// normalizeOwnSlot heals a stored mapping that predates the write-time rule: a
// harness-own bucket carrying another harness's backend reads back as the
// backend the slot actually runs on (what resolveSlotBackend would store for the
// same model), so raw readers (config.show, config.list, HarnessTiers, the
// dashboard tier matrix) agree with config.resolve_agent. Matching, omitted and
// non-own (default, pi) backends are left untouched; nothing else is changed.
func normalizeOwnSlot(key string, mapping AgentTier) AgentTier {
	if mapping.Backend == "" || slotBackendMatches(key, mapping.Backend) {
		return mapping
	}
	mapping.Backend, _ = resolveSlotBackend(key, "", mapping.Model)
	return mapping
}

// resolveSlotBackend is the backend an agents.tier write stores for the
// bucket key. An explicit backend naming another harness's slot is refused. An
// omitted one is the bucket's own harness once a model is set, except werk,
// which keeps it omitted: the slot runs on werk whatever its model's name
// suggests, so a model such as anthropic/claude-haiku-4.5 is not read as
// claude. The default and pi buckets infer it from the model as they always
// did.
func resolveSlotBackend(key, backend, model string) (string, error) {
	if !ownsSlot(key) {
		if backend == "" {
			backend = InferBackend(model)
		}
		return backend, nil
	}
	if backend != "" {
		if !slotBackendMatches(key, backend) {
			return "", fmt.Errorf("backend %q does not match harness %q: agent.spawn launches a %s slot on %s itself, so the slot cannot name another harness's backend; omit backend, or route a tier to another harness with config.tune key \"agent.tier_routing\" (for example {\"nodes\":{\"implement\":{\"large\":\"claude.large\"}}})", backend, key, key, key)
		}
		return backend, nil
	}
	switch {
	case model == "", key == "werk":
		return "", nil
	case key == "pi-rpc":
		return "pi-rpc", nil
	}
	return key, nil
}
