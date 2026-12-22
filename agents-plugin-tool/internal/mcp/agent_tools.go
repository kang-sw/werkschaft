package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wswake"
)

// agent_tools.go is the agent.* tools: agent.spawn, agent.interrupt,
// agent.list and agent.tiers. A lead session's server calls the dashboard
// daemon's runner (ServerOptions.Agents) with the lead as the caller; a
// spawned agent's attached ws-mcp has no runner and forwards each call to
// the runner's token route on its capability token (worker_forward.go).
// The runner checks harness availability for each tier.

// AgentHost is the daemon runner interface shared by agent tools, live rows and legacy history reads.
type AgentHost interface {
	AgentRunner
	Watch(func(wsagent.State)) (stop func())
	Lineage(id string) (wsagent.State, error)
	Children(parent wsagent.ParentRef) []wsagent.State
	Transcript(id string) ([]wslive.RingRecord, error)
}

// AgentRunner is the daemon runner's agent.* side (*wsagent.Runner).
type AgentRunner interface {
	AgentSpawn(wsagent.AgentCaller, wsagent.AgentSpawnRequest) (wsagent.AgentSpawnResult, error)
	AgentSpawnPlaybook(wsagent.AgentCaller, wsagent.AgentPlaybookSpawnRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentSpawnResult, error)
	AgentSpawnBatch(wsagent.AgentCaller, wsagent.AgentBatchRequest, wsagent.AgentPlaybookRenderer) (wsagent.AgentBatchResult, error)
	AgentCollectionRelease(wsagent.AgentCaller, string) error
	AgentInterrupt(wsagent.AgentCaller, string) (wsagent.AgentInterruptResult, error)
	AgentGrant(wsagent.AgentCaller, wsagent.AgentGrantRequest) (wsagent.AgentGrantResult, error)
	AgentRevoke(wsagent.AgentCaller, wsagent.AgentRevokeRequest) (wsagent.AgentRevokeResult, error)
	AgentList(wsagent.AgentCaller) []wsagent.AgentChild
	AgentTiers(wsagent.AgentCaller) (wsagent.AgentTiers, error)
	// Deliver is the wake seam: Send, plus the sender's notice when a
	// sleeping child's start admission refuses.
	Deliver(id string, d wsagent.Delivery) (wsagent.State, error)
}

// spawnTierPolicyError refuses an explicit tier that names a disabled harness
// before dynamic routing or a host runner call. Bare sizes fall through to the
// runner when project routing re-points them; routed and role tiers remain the
// runner's authority.
func spawnTierPolicyError(opts wsconfig.Options, callerHarness, tier string) error {
	policy := wsconfig.LoadHarnessPolicy(opts)
	raw := strings.ToLower(strings.TrimSpace(wsconfig.DirectTierToken(strings.TrimSpace(tier))))
	if raw == "" {
		return nil
	}
	if harness, size, dotted := strings.Cut(raw, "."); dotted && wsconfig.NormalizedTier(size) != "" {
		return policy.Check(wsagent.TierRuntimeHarness(harness))
	}
	if wsconfig.NormalizedTier(raw) != "" {
		if bareRouted(raw, opts) {
			return nil
		}
		concrete := wsagent.TierRuntimeHarness(strings.ToLower(strings.TrimSpace(callerHarness)))
		if concrete == "" {
			return nil
		}
		return policy.Check(concrete)
	}
	return nil
}

func isAgentTool(name string) bool {
	switch name {
	case "agent.grant", "agent.revoke", "agent.spawn", spawnPlaybookTool, spawnBatchTool, collectionReleaseTool, "agent.interrupt", "agent.list", "agent.tiers":
		return true
	}
	return false
}

// agentListed reports whether tools/list shows the agent.* tools: where a
// call can reach a runner, the daemon's own (a lead) or over a token (a
// spawned agent).
func (s *Server) agentListed() bool {
	// A daemon-side render for a hosted lead has no runner of its own, but
	// renders for the lead's daemon-hosted connection, which lists them.
	return s.agents != nil || s.workerForwards() || s.connectionDescriptor().leadRender
}

func (s *Server) handleAgentTool(ctx context.Context, id json.RawMessage, tool string, args map[string]any) response {
	if s.workerForwards() {
		return s.handleAgentForward(ctx, id, tool, args)
	}
	key, err := s.requireLeadSessionKey(tool, args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	if s.agents == nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: spawned agents run in the dashboard daemon's agent runner, and this MCP server is not hosted by the dashboard daemon (it runs as a ws-mcp process of its own, after the daemon refused its connection); restart the session once the dashboard daemon accepts it", tool))
	}
	entry, found := s.lookupSession(key)
	if !found {
		return toolTextResponse(id, "", fmt.Errorf("%s: unknown_session: session key not found", tool))
	}
	// Hosted backends may declare a harness without entering connection
	// detection (and its config defaults). Use the same fallback as renders
	// so agent.tiers and bare agent.spawn tiers agree.
	replyID := s.mailboxReplyID(key)
	caller := wsagent.LeadCaller(replyID, entry.root, s.playbookHarness(), s.sessionConfigOptions(key))
	caller.VerifiedBackend = s.agentAdmissionBackend()
	caller.PolicyKey = key
	runner := s.agents
	switch tool {
	case "agent.grant", "agent.revoke":
		return s.handleAgentGrant(ctx, id, tool, args, &caller)
	case spawnBatchTool:
		return s.handleAgentBatch(ctx, id, key, caller, args)
	case collectionReleaseTool:
		collection, err := stringArg(tool, "id", args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		return agentReleaseResponse(id, collection, runner.AgentCollectionRelease(caller, collection))
	case spawnPlaybookTool:
		req, err := parseAgentPlaybookSpawn(args, false)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		res, err := runner.AgentSpawnPlaybook(caller, req, s.renderAgentPlaybook)
		return agentPlaybookSpawnResponse(id, res, args, false, err)
	case "agent.spawn":
		req, err := agentSpawnRequest(args, false)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		if err := spawnTierPolicyError(caller.Config, caller.Harness, req.Tier); err != nil {
			return agentFailure(id, tool, err)
		}
		req.Tier = s.maybeRouteDynamicTier(ctx, key, replyID, caller.Harness, caller.Config, req, func() (wsagent.AgentTiers, error) {
			return runner.AgentTiers(caller)
		})
		res, err := runner.AgentSpawn(caller, req)
		if err != nil {
			return agentFailure(id, tool, err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, res, nil)
		}
		return toolTextResponse(id, formatAgentSpawn(res, false), nil)
	case "agent.interrupt":
		address, err := stringArg(tool, "address", args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		res, err := runner.AgentInterrupt(caller, address)
		if err != nil {
			return agentFailure(id, tool, err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, res, nil)
		}
		return toolTextResponse(id, formatAgentInterrupt(res), nil)
	case "agent.list":
		return agentListResponse(id, runner.AgentList(caller), args)
	case "agent.tiers":
		res, err := runner.AgentTiers(caller)
		if err != nil {
			return agentFailure(id, tool, err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, res, nil)
		}
		return toolTextResponse(id, formatAgentTiers(res), nil)
	}
	return toolTextResponse(id, "", fmt.Errorf("unknown tool: %s", tool))
}

// agentAdmissionBackend is the backend this connection's caller is verified
// to run on, which worker admission decides from: the open conversation the
// connection is authenticated as, looked up in the daemon runner's memory
// (CallerBindingReader.CallerBackend). The authentication is a hosted
// session token's binding (ServerOptions.Conversation, never decoded from a
// launcher's hello) or, on a launcher connection, the worker capability
// token the runner issued into its environment. Connection hints never
// count (the launcher hello's harness and its hosted-session variables come
// from the environment, and initialize trusts the client's declared name):
// playbookHarness selects tiers only. "" is no verified binding (an unbound
// launcher connection, such as a lead started outside the daemon), refused
// by any harness that admits same-harness callers alone.
func (s *Server) agentAdmissionBackend() string {
	if s.callerBinding == nil {
		return ""
	}
	return s.callerBinding.CallerBackend(s.conversation, strings.TrimSpace(s.getenv(wsagent.EnvPiToken)))
}

// handleAgentForward runs a spawned agent's agent.* call through the
// daemon's token route (wsagent serveAgentToken).
func (s *Server) handleAgentForward(ctx context.Context, id json.RawMessage, tool string, args map[string]any) response {
	key, _ := args["session_key"].(string)
	if strings.TrimSpace(key) == "" {
		return toolTextResponse(id, "", fmt.Errorf("%s: session_key is required", tool))
	}
	if _, found := s.lookupSession(strings.TrimSpace(key)); !found {
		return toolTextResponse(id, "", fmt.Errorf("%s: unknown_session: session key not found", tool))
	}
	switch tool {
	case "agent.grant", "agent.revoke":
		return s.handleAgentGrant(ctx, id, tool, args, nil)
	case spawnBatchTool:
		return s.forwardAgentBatch(ctx, id, strings.TrimSpace(key), args)
	case collectionReleaseTool:
		collection, err := stringArg(tool, "id", args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		var res map[string]string
		err = agentRouteCapability(s.workerCall(ctx, collectionReleaseTool, map[string]string{"id": collection}, workerForwardTimeout, &res), "collection requires batch support")
		return agentReleaseResponse(id, collection, err)
	case spawnPlaybookTool:
		return s.forwardAgentPlaybook(ctx, id, args)
	case "agent.spawn":
		req, err := agentSpawnRequest(args, false)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		trimmedKey := strings.TrimSpace(key)
		req.Tier = s.maybeRouteDynamicTier(ctx, trimmedKey, s.mailboxReplyID(trimmedKey), s.playbookHarness(), s.sessionConfigOptions(trimmedKey), req, func() (wsagent.AgentTiers, error) {
			var tiers wsagent.AgentTiers
			if err := s.workerCall(ctx, "agent.tiers", map[string]any{}, workerForwardTimeout, &tiers); err != nil {
				return wsagent.AgentTiers{}, err
			}
			return tiers, nil
		})
		body := map[string]any{"prompt": req.Prompt, "tier": req.Tier, "authority": req.Authority,
			"system_prompt": req.SystemPrompt, "system_prompt_path": req.SystemPromptPath,
			"cwd": req.Cwd, "worktree": req.Worktree, "label": req.Label}
		var res wsagent.AgentSpawnResult
		if err := s.workerCall(ctx, tool, body, workerForwardTimeout, &res); err != nil {
			return agentFailure(id, tool, err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, res, nil)
		}
		return toolTextResponse(id, formatAgentSpawn(res, true), nil)
	case "agent.interrupt":
		address, err := stringArg(tool, "address", args)
		if err != nil {
			return toolTextResponse(id, "", err)
		}
		var res wsagent.AgentInterruptResult
		if err := s.workerCall(ctx, tool, map[string]any{"address": address}, workerForwardTimeout, &res); err != nil {
			return agentFailure(id, tool, err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, res, nil)
		}
		return toolTextResponse(id, formatAgentInterrupt(res), nil)
	case "agent.list":
		var answer struct {
			Agents []wsagent.AgentChild `json:"agents"`
		}
		if err := s.workerCall(ctx, tool, map[string]any{}, workerForwardTimeout, &answer); err != nil {
			return agentFailure(id, tool, err)
		}
		return agentListResponse(id, answer.Agents, args)
	case "agent.tiers":
		var res wsagent.AgentTiers
		if err := s.workerCall(ctx, tool, map[string]any{}, workerForwardTimeout, &res); err != nil {
			return agentFailure(id, tool, err)
		}
		if wantsJSON(args) {
			return toolJSONResponse(id, res, nil)
		}
		return toolTextResponse(id, formatAgentTiers(res), nil)
	}
	return toolTextResponse(id, "", fmt.Errorf("unknown tool: %s", tool))
}

// agentSpawnRequest reads agent.spawn's arguments. The runner checks
// authority, tier, and the at-most-one pairs.
func agentSpawnRequest(args map[string]any, item bool) (wsagent.AgentSpawnRequest, error) {
	const tool = "agent.spawn"
	if item {
		if err := batchItemEnvelopeArg(args); err != nil {
			return wsagent.AgentSpawnRequest{}, err
		}
	}
	prompt, err := rawStringArg(tool, "prompt", args)
	if err == nil && strings.TrimSpace(prompt) == "" {
		err = fmt.Errorf("%s: prompt is required", tool)
	}
	if err != nil {
		return wsagent.AgentSpawnRequest{}, err
	}
	str := func(name string) string {
		v, _ := args[name].(string)
		return v
	}
	return wsagent.AgentSpawnRequest{
		Prompt:           prompt,
		Tier:             wsconfig.DirectTierToken(str("tier")),
		SystemPrompt:     str("system_prompt"),
		SystemPromptPath: str("system_prompt_path"),
		Authority:        str("authority"),
		Cwd:              str("cwd"),
		Worktree:         str("worktree"),
		Label:            str("label"),
	}, nil
}

// agentFailure is a refused agent.* call; the runner's refusals already
// name the tool.
func agentFailure(id json.RawMessage, tool string, err error) response {
	if !strings.HasPrefix(err.Error(), tool+": ") {
		err = fmt.Errorf("%s: %w", tool, err)
	}
	return toolTextResponse(id, "", err)
}

// agentFollowUp is how a caller sends a child a follow-up: mail to its
// address, which the daemon routes to the child it owns.
func agentFollowUp(address string) string {
	return fmt.Sprintf("Send it a follow-up with mailbox.send(to: %q): a running turn takes it as a steer where its harness allows one, else its next turn does; a sleeping child wakes for it. In Code Mode, call mailbox.send through ws/do using ws.mailbox_send({...}); it is not a direct mcp__ws__mailbox_send tool.", address)
}

func formatAgentSpawn(res wsagent.AgentSpawnResult, worker bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "spawned agent %s (%s); its first turn runs now.\n", res.Address, res.Status)
	if worker {
		b.WriteString("Its completion mail contains the final text (or (no final message) if empty) on success with no pending work, or an explicit failed/interrupted notice even with pending work. It arrives in your mailbox: steered into your running turn, or waking you when you are idle. Your own successful turn-end mail is suppressed while you have open children or other pending work; failed/interrupted notices still arrive, so you may end your turn while it works.\n")
	} else {
		b.WriteString("Its completion mail contains the final text (or (no final message) if empty) on success with no pending work, or an explicit failed/interrupted notice even with pending work. It arrives in this session's mailbox: end your turn and let it arrive. It sleeps after its idle timer and wakes on its next message.\n")
	}
	b.WriteString(agentFollowUp(res.Address) + "\n")
	for _, warning := range res.Warnings {
		if text := oneLine(warning); text != "" {
			fmt.Fprintf(&b, "warning: %s\n", text)
		}
	}
	return b.String()
}

func formatAgentInterrupt(res wsagent.AgentInterruptResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "interrupted agent %s (%s); it stays, and its next message starts a new turn.\n", res.Address, res.Status)
	if len(res.Returned) > 0 {
		b.WriteString("Messages it had not taken yet, handed back:\n")
		for _, m := range res.Returned {
			fmt.Fprintf(&b, "- %s\n", oneLine(m))
		}
	}
	return b.String()
}

func formatAgentList(children []wsagent.AgentChild) string {
	if len(children) == 0 {
		return "no child agents\n"
	}
	var b strings.Builder
	for _, c := range children {
		fmt.Fprintf(&b, "%s  %s  %s  %s  %s/%s  %s", c.Address, c.State, orDash(c.Tier), orDash(string(c.Authority)), orDash(c.Model), orDash(c.Effort), orDash(c.Cwd))
		if c.Label != "" {
			fmt.Fprintf(&b, "  %q", oneLine(c.Label))
		}
		if c.ActiveExecJobs > 0 {
			fmt.Fprintf(&b, "  active_exec_jobs: %d", c.ActiveExecJobs)
		}
		if c.Held > 0 {
			fmt.Fprintf(&b, "  held %d", c.Held)
		}
		if c.Error != "" {
			fmt.Fprintf(&b, "  error: %s", oneLine(c.Error))
		}
		b.WriteString("\n")
		if len(c.Grants) > 0 {
			fmt.Fprintf(&b, "  grants: %s\n", grantViewsText(c.Grants))
		}
		if len(c.SubtreeGrants) > 0 || c.SubtreeGrantsMore > 0 {
			b.WriteString("  subtree grants:")
			for _, g := range c.SubtreeGrants {
				fmt.Fprintf(&b, " %s %q %s by %s %s;", g.Address, oneLine(g.Label), g.GrantID, g.By, oneLine(g.Summary))
			}
			if c.SubtreeGrantsMore > 0 {
				fmt.Fprintf(&b, " +%d more", c.SubtreeGrantsMore)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func formatAgentTiers(t wsagent.AgentTiers) string {
	var b strings.Builder
	entries := func(title string, list []wsagent.AgentTierEntry) {
		fmt.Fprintf(&b, "%s:\n", title)
		if len(list) == 0 {
			b.WriteString("  (none)\n")
		}
		for _, e := range list {
			fmt.Fprintf(&b, "  %s: %s/%s\n", e.Tier, orDash(e.Model), orDash(e.Effort))
		}
	}
	entries(fmt.Sprintf("native (bare tiers on this session's harness, %s)", orDash(t.Harness)), t.Native)
	entries("ext (<harness>.<tier>)", t.Ext)
	b.WriteString("aliases (agent.tier_aliases):\n")
	if len(t.Aliases) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, a := range t.Aliases {
		if a.Error != "" {
			fmt.Fprintf(&b, "  %s -> %s: not spawnable now: %s\n", a.Alias, a.Target, a.Error)
			continue
		}
		fmt.Fprintf(&b, "  %s -> %s: %s/%s\n", a.Alias, a.Target, orDash(a.Model), orDash(a.Effort))
	}
	if len(t.Unavailable) > 0 {
		b.WriteString("unavailable harnesses:\n")
		for _, u := range t.Unavailable {
			fmt.Fprintf(&b, "  %s\n", oneLine(u))
		}
	}
	formatAgentRouting(&b, t.Routing)
	return b.String()
}

// formatAgentRouting is agent.tiers' routing section in text: each bundle
// and routed tier with its trace and binding, then the aliases that shadow
// graph names. Nil (no graph) writes nothing.
func formatAgentRouting(b *strings.Builder, r *wsagent.AgentRouting) {
	if r == nil {
		return
	}
	b.WriteString("routing (agent.tier_routing; pass a <role>:<size> render recommendation or a bundle name as tier):\n")
	if r.Error != "" {
		fmt.Fprintf(b, "  unavailable: %s\n", oneLine(r.Error))
		return
	}
	entry := func(e wsagent.AgentRouteEntry) {
		if e.Error != "" {
			name := e.Trace
			if name == "" {
				name = e.Tier
			}
			fmt.Fprintf(b, "  %s: not spawnable now: %s\n", name, oneLine(e.Error))
			return
		}
		model := orDash(e.Model)
		if e.Provider != "" {
			model = e.Provider + " " + model
		}
		fmt.Fprintf(b, "  %s: %s/%s\n", e.Trace, model, orDash(e.Effort))
	}
	b.WriteString(" bundles:\n")
	if len(r.Bundles) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, e := range r.Bundles {
		entry(e)
	}
	b.WriteString(" routes:\n")
	for _, e := range r.Routes {
		entry(e)
	}
	for _, c := range r.Collisions {
		fmt.Fprintf(b, "  collision: %s\n", c)
	}
}

// AgentWakeRefused is the daemon runner's Options.WakeRefused: it tells the
// sender of a message queued for a sleeping agent whose wake admission
// refused, with one system mail to the sender's reply-id queue, and wakes
// the mailbox waits. A failed post is logged to log.
func AgentWakeRefused(log io.Writer) func(from, id, reason string) {
	return func(from, id, reason string) {
		content := AgentWakeRefusedText(id, reason)
		if err := (wsmailbox.Paths{}).Store().PostSystem(from, "agent:"+id, content, time.Now()); err != nil {
			if log != nil {
				fmt.Fprintf(log, "agent %s: wake refusal to %s: %v\n", id, from, err)
			}
			return
		}
		wswake.Mailbox.Wake()
	}
}

// AgentWakeUndeliverable reports a permanently refused worker wake.
func AgentWakeUndeliverable(log io.Writer) func(from, id, reason string) {
	return func(from, id, reason string) {
		content := AgentWakeUndeliverableText(id, reason)
		if err := (wsmailbox.Paths{}).Store().PostSystem(from, "agent:"+id, content, time.Now()); err != nil {
			if log != nil {
				fmt.Fprintf(log, "agent %s: undeliverable message to %s: %v\n", id, from, err)
			}
			return
		}
		wswake.Mailbox.Wake()
	}
}

// AgentCheckoutReleased is the daemon runner's Options.CheckoutReleased: it
// tells the sender of a message for an agent whose worktree was released
// after the agent was bound there, with one system mail naming that
// worktree, and wakes the mailbox waits. A failed post is logged to log.
func AgentCheckoutReleased(log io.Writer) func(from, id, checkout, reason string) {
	return func(from, id, checkout, reason string) {
		content := AgentCheckoutReleasedText(id, checkout, reason)
		if err := (wsmailbox.Paths{}).Store().PostSystem(from, "agent:"+id, content, time.Now()); err != nil {
			if log != nil {
				fmt.Fprintf(log, "agent %s: checkout release refusal to %s: %v\n", id, from, err)
			}
			return
		}
		wswake.Mailbox.Wake()
	}
}

func agentSpawnDescription(worker bool) string {
	parts := []string{
		"Spawn a child. Read-only blocks commits/ticket edits.",
	}
	if worker {
		parts = append(parts,
			"Completion mail steers running turns or wakes idle parents when clear or failed.")
	} else {
		parts = append(parts,
			"Completion mail arrives when clear or failed; end your turn to receive it.")
	}
	parts = append(parts,
		"Mail steers turns; wakes idle children.")
	return strings.Join(parts, " ")
}

// agentWorkerTool is tool, an agent.* definition, as a spawned agent
// reads it (workerForwards).
func agentWorkerTool(tool map[string]any) map[string]any {
	name, _ := tool["name"].(string)
	clone := make(map[string]any, len(tool))
	for k, v := range tool {
		clone[k] = v
	}
	if name == "agent.spawn" {
		clone["description"] = agentSpawnDescription(true)
	}
	if desc, ok := clone["description"].(string); ok {
		desc = strings.ReplaceAll(desc, "this session's", "your")
		clone["description"] = strings.ReplaceAll(desc, "this session ", "you ")
	}
	schema, ok := tool["inputSchema"].(map[string]any)
	if !ok {
		return clone
	}
	props, _ := schema["properties"].(map[string]any)
	schemaClone := make(map[string]any, len(schema))
	for k, v := range schema {
		schemaClone[k] = v
	}
	propsClone := make(map[string]any, len(props))
	for k, v := range props {
		propsClone[k] = v
	}
	propsClone["session_key"] = stringProperty("Your own ws session key, from your instructions.")
	for _, arg := range []string{"cwd", "worktree", "system_prompt_path", "tier", "authority"} {
		if p, ok := propsClone[arg].(map[string]string); ok {
			d := strings.ReplaceAll(p["description"], "relative to the session's root", "relative to your own working directory")
			d = strings.ReplaceAll(d, "Relative to the session's root", "Relative to your own working directory")
			d = strings.ReplaceAll(d, "relative to session root", "relative to your own working directory")
			d = strings.ReplaceAll(d, "Relative to session root", "Relative to your own working directory")
			d = strings.ReplaceAll(d, "Root-relative", "Relative to your own working directory")
			d = strings.ReplaceAll(d, "root-relative", "relative to your own working directory")
			d = strings.ReplaceAll(d, "Default: the session's root", "Default: your own working directory")
			d = strings.ReplaceAll(d, "default: the session's root", "default: your own working directory")
			d = strings.ReplaceAll(d, "the session's root", "your own working directory")
			d = strings.ReplaceAll(d, "The session's root", "Your own working directory")
			d = strings.ReplaceAll(d, "the session root", "your own working directory")
			d = strings.ReplaceAll(d, "The session root", "Your own working directory")
			d = strings.ReplaceAll(d, "this session's own", "your own")
			d = strings.ReplaceAll(d, "this session", "you")
			propsClone[arg] = stringProperty(d)
		}
	}
	schemaClone["properties"] = propsClone
	clone["inputSchema"] = schemaClone
	return clone
}

func orDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// AgentWakeRefusedText formats the shared local and remote sender notice.
func AgentWakeRefusedText(id, reason string) string {
	return fmt.Sprintf("The wake of agent %s was refused: %s\nYour message stays queued for it and reaches it when it next wakes.", wsagent.AgentAddress(id), reason)
}

// AgentWakeUndeliverableText formats the shared local and remote sender notice.
func AgentWakeUndeliverableText(id, reason string) string {
	return fmt.Sprintf("Your message did not reach agent %s because its wake was permanently refused: %s", wsagent.AgentAddress(id), reason)
}

// AgentCheckoutReleasedText formats the shared local and remote sender notice.
func AgentCheckoutReleasedText(id, checkout, reason string) string {
	if strings.TrimSpace(reason) == "" {
		reason = fmt.Sprintf("its worktree %s was released after it was bound there", checkout)
	}
	return fmt.Sprintf("Your message did not reach agent %s and will not: %s.\nReleased worktree: %s", wsagent.AgentAddress(id), strings.TrimSuffix(strings.TrimSpace(reason), "."), checkout)
}
