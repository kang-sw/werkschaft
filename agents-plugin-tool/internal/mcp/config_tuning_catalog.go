package mcp

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"io/fs"
	"maps"
	"slices"
	"strconv"
	"strings"
)

func buildTuningCatalog(rsrcRoot fs.FS, resolver *wsconfig.Resolver, sessionKey, harness string, noAgentMode bool, configOpts wsconfig.Options, registries ...map[string]wsagent.BackendRegistration) (tuningCatalog, error) {
	return buildTuningCatalogIn(rsrcRoot, resolver, sessionKey, wsconfig.TierContext{CallerHarness: harness}, noAgentMode, configOpts, registries...)
}

// buildTuningCatalogIn is buildTuningCatalog with the agent.tier_routing
// traces resolved in tierCtx (the session's discovered root lead and
// bundles); tierCtx.CallerHarness is the session harness the per-harness
// knobs read.
func buildTuningCatalogIn(rsrcRoot fs.FS, resolver *wsconfig.Resolver, sessionKey string, tierCtx wsconfig.TierContext, noAgentMode bool, configOpts wsconfig.Options, registries ...map[string]wsagent.BackendRegistration) (tuningCatalog, error) {
	harness := tierCtx.CallerHarness
	points, err := scanOverridePoints(rsrcRoot)
	if err != nil {
		return tuningCatalog{}, err
	}
	promptListing := buildPromptOverrideListing(points, resolver, sessionKey)

	catalog := tuningCatalog{Knobs: make([]tuningKnob, 0, len(promptListing)+5)}
	// appendKnob drives the noAgentMode cut off each entry's NoAgentVisible
	// flag rather than a positional early-return, so a knob's agentless
	// visibility is declared per-entry instead of depending on append order.
	appendKnob := func(entry configKeyEntry, knob tuningKnob) {
		if noAgentMode && !entry.NoAgentVisible {
			return
		}
		knob.RepoScope = entry.RepoScoped()
		if knob.RepoScope {
			knob.RepoKey = entry.RepoKey()
		}
		catalog.Knobs = append(catalog.Knobs, knob)
	}

	values, valuesErr := wsconfig.GlobalHarnessInstructionValues(configOpts)
	if valuesErr != nil {
		return tuningCatalog{}, valuesErr
	}
	names := map[string]bool{}
	for name := range values {
		names[name] = true
	}
	for _, name := range wsconfig.ShippedHarnessInstructionHarnesses() {
		names[name] = true
	}
	for _, registry := range registries {
		for name := range registry {
			names[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		key := wsconfig.HarnessInstructionsKey(name)
		h, err := wsconfig.GlobalHarnessInstructions(configOpts, name)
		knob := tuningKnob{ID: key, Kind: "harness_instructions", Description: "Global harness and exact-model instructions. Edit one level at a time on the Settings page.", Current: h}
		if err != nil {
			knob.Error = err.Error()
		}
		appendKnob(harnessInstructionsEntry(key), knob)
	}
	for _, p := range promptListing {
		entry := promptKnobEntry(p.PointId)
		appendKnob(entry, tuningKnob{
			ID:          entry.Key,
			Kind:        "prompt_override",
			Description: p.Desc,
			Writer: tuningWriter{
				Tool:           entry.WriterTool,
				FixedArguments: map[string]string{"key": entry.Key},
			},
			Reset: &tuningWriter{
				Tool:           entry.ResetTool,
				FixedArguments: map[string]string{"key": entry.Key, "reset": "true"},
			},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        p.Overrides,
		})
	}

	subagentEntry := registryEntryByKey(wsconfig.ItemWorkflowPreferSubagent)
	appendKnob(subagentEntry, tuningKnob{
		ID:          "workflow.prefer_subagent",
		Kind:        "workflow_preference",
		Description: "Delegation posture, the sole delegation-policy knob, strictly on or off; generic preference.<slot> entries never change it. on (builtin) adds a standing line to use the /lead-delegate routing playbook for bounded investigation, diagnosis, drafting, and low-impact operational work, dispatching via configured tier routing and agent.spawn_playbook in hosted Werkschaft or host-native subagents in standalone wsflow. off permits the lead to do that work directly in its own context, while /lead-run, /lead-delegate, and the required independent review stay in force. A change takes effect immediately on the delegation nudge for direct file operations; a hosted Werkschaft lead also receives the new posture in its ambient context on its next turn, and later workflow-manual loads render it. Cost: on spends one fresh subagent context per delegated task and keeps the lead's context lean over a long session; off fills the lead's context with the work it does itself. Resolves session > project > repo > global > builtin, the first scope holding a value winning; a scope-less write lands in global, and writes need a lead session_key at every scope.",
		Writer:      tuningWriter{Tool: subagentEntry.WriterTool, FixedArguments: map[string]string{"key": subagentEntry.Key}},
		Reset: &tuningWriter{
			Tool:           subagentEntry.ResetTool,
			FixedArguments: map[string]string{"key": subagentEntry.Key, "reset": "true"},
		},
		SelectorFields: subagentEntry.SelectorFields,
		ValueFields:    subagentEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, wsconfig.ItemWorkflowPreferSubagent),
	})

	diagramEntry := registryEntryByKey(wsconfig.ItemWorkflowPreferDiagram)
	appendKnob(diagramEntry, tuningKnob{
		ID:          "workflow.prefer_diagram",
		Kind:        "workflow_preference",
		Description: "Whiteboard explanation style (builtin off). on prefers concise diagrams and compact comparison tables with brief surrounding text; off preserves the existing playbook. Applies from the next whiteboard playbook or enabled workflow-manual read. Defaults to global across harnesses; session, project, and repo overrides are supported.",
		Writer:      tuningWriter{Tool: diagramEntry.WriterTool, FixedArguments: map[string]string{"key": diagramEntry.Key}},
		Reset: &tuningWriter{
			Tool:           diagramEntry.ResetTool,
			FixedArguments: map[string]string{"key": diagramEntry.Key, "reset": "true"},
		},
		SelectorFields: diagramEntry.SelectorFields,
		ValueFields:    diagramEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, wsconfig.ItemWorkflowPreferDiagram),
	})

	emojiEntry := registryEntryByKey(wsconfig.ItemWorkflowWhiteboardLogEmoji)
	appendKnob(emojiEntry, tuningKnob{
		ID:          "workflow.whiteboard_log_emoji",
		Kind:        "workflow_preference",
		Description: "Status prefix emoji for wb:log lines only (builtin off). on opens each log line with one status emoji; ordinary chat prose stays unchanged. Defaults to global across harnesses; session, project, and repo overrides are supported.",
		Writer:      tuningWriter{Tool: emojiEntry.WriterTool, FixedArguments: map[string]string{"key": emojiEntry.Key}},
		Reset: &tuningWriter{
			Tool:           emojiEntry.ResetTool,
			FixedArguments: map[string]string{"key": emojiEntry.Key, "reset": "true"},
		},
		SelectorFields: emojiEntry.SelectorFields,
		ValueFields:    emojiEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, wsconfig.ItemWorkflowWhiteboardLogEmoji),
	})

	whiteboardEntry := registryEntryByKey(wsconfig.ItemWorkflowWhiteboardEnabled)
	appendKnob(whiteboardEntry, tuningKnob{
		ID:          whiteboardEntry.Key,
		Kind:        "workflow_preference",
		Description: "Session whiteboard as the lead's primary channel (builtin off), per harness. on adds a workflow-manual section, from the next workflow-manual load, that puts every item asked of the user and every explanation on a local HTML page the server renders, leaving the terminal a one-line pointer; off keeps asks and explanations in terminal text. The whiteboard tools work either way, and a session's first successful whiteboard.update turns this on at session scope when it resolves off (an explicit session value stays). A write lands in the session's harness bucket unless harness names another (* for every harness), and in global scope (all of the user's projects) unless scope names another. A read takes the session's harness bucket from any scope first, then the * bucket from any scope. Cost: on needs a browser tab beside the terminal and one whiteboard update per turn; off keeps everything in the terminal.",
		Writer:      tuningWriter{Tool: whiteboardEntry.WriterTool, FixedArguments: map[string]string{"key": whiteboardEntry.Key}},
		Reset: &tuningWriter{
			Tool:           whiteboardEntry.ResetTool,
			FixedArguments: map[string]string{"key": whiteboardEntry.Key, "reset": "true"},
		},
		SelectorFields: whiteboardEntry.SelectorFields,
		ValueFields:    whiteboardEntry.ValueFields,
		Current:        currentHarnessBucketedValue(resolver, sessionKey, whiteboardEntry.Key, harness),
	})

	trackerEntry := registryEntryByKey(wsconfig.ItemWorkflowTrackerEnabled)
	appendKnob(trackerEntry, tuningKnob{
		ID:          trackerEntry.Key,
		Kind:        "workflow_preference",
		Description: "Tracker section of the workflow manual (builtin off), per harness. on adds the tracker section, from the next workflow-manual load, which tells the lead to record work in the user's registered tracker stores; off leaves it out. The tracker tools work either way in a top-level lead session, and a session's first successful tracker tool call turns this on at session scope when it resolves off (an explicit session value stays). The background poll and the lead-session-start check run for every registered store whatever this says. A write lands in the session's harness bucket unless harness names another (* for every harness), and in global scope (all of the user's projects) unless scope names another. A read takes the session's harness bucket from any scope first, then the * bucket from any scope.",
		Writer:      tuningWriter{Tool: trackerEntry.WriterTool, FixedArguments: map[string]string{"key": trackerEntry.Key}},
		Reset: &tuningWriter{
			Tool:           trackerEntry.ResetTool,
			FixedArguments: map[string]string{"key": trackerEntry.Key, "reset": "true"},
		},
		SelectorFields: trackerEntry.SelectorFields,
		ValueFields:    trackerEntry.ValueFields,
		Current:        currentHarnessBucketedValue(resolver, sessionKey, trackerEntry.Key, harness),
	})

	idleEntry := leadIdleTimeoutKey.entry()
	appendKnob(idleEntry, tuningKnob{
		ID: idleEntry.Key, Kind: "hosted", Description: leadIdleTimeoutKey.Description,
		Writer:         tuningWriter{Tool: idleEntry.WriterTool, FixedArguments: map[string]string{"key": idleEntry.Key}},
		Reset:          &tuningWriter{Tool: idleEntry.ResetTool, FixedArguments: map[string]string{"key": idleEntry.Key, "reset": "true"}},
		SelectorFields: idleEntry.SelectorFields, ValueFields: idleEntry.ValueFields,
		Current: currentWorkflowPreference(resolver, sessionKey, idleEntry.Key),
	})

	hostedPackageEntry := registryEntryByKey(wsconfig.HostedPluginPackageKey)
	appendKnob(hostedPackageEntry, tuningKnob{
		ID:          hostedPackageEntry.Key,
		Kind:        "hosted",
		Description: "Plugin package for daemon-launched Claude and Pi leads and the ws MCP attached to spawned conversations. Global-only; builtin wsflow, independent of the daemon starter. Changes apply at the next process start, not to running or holder-reattached processes. Non-hosted sessions keep their own package. If the selected package is unavailable, the daemon uses its own package with a visible warning.",
		Writer:      tuningWriter{Tool: hostedPackageEntry.WriterTool, FixedArguments: map[string]string{"key": hostedPackageEntry.Key}},
		Reset: &tuningWriter{
			Tool:           hostedPackageEntry.ResetTool,
			FixedArguments: map[string]string{"key": hostedPackageEntry.Key, "reset": "true"},
		},
		ValueFields: hostedPackageEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, hostedPackageEntry.Key),
	})

	workflowProfileEntry := registryEntryByKey(wsconfig.ItemWorkflowProfile)
	appendKnob(workflowProfileEntry, tuningKnob{
		ID:          workflowProfileEntry.Key,
		Kind:        "workflow_preference",
		Description: "Lead playbook profile (builtin direct), per harness. direct reads the base lead playbooks; orchestrate selects the orchestrate variant of each lead playbook that has one, from the next workflow-manual or playbook load, and the lead then works through sub-leads, which run tickets through workers that delegate and explore. It applies to top-level lead sessions only; a sub-lead or worker always reads the base playbooks. orchestrate needs a host that supports nested subagent spawn (lead -> sub-lead -> worker -> delegate -> explore); config.tune warns when a harness it is set for is not verified to. A write lands in the session's harness bucket unless harness names another (* for every harness), and in global scope (all of the user's projects) unless scope names another. A read takes the session's harness bucket from any scope first, then the * bucket from any scope. Cost: orchestrate spends more agents per ticket and keeps the lead's own context lean; direct spawns fewer agents and keeps more work in the lead's context.",
		Writer:      tuningWriter{Tool: workflowProfileEntry.WriterTool, FixedArguments: map[string]string{"key": workflowProfileEntry.Key}},
		Reset: &tuningWriter{
			Tool:           workflowProfileEntry.ResetTool,
			FixedArguments: map[string]string{"key": workflowProfileEntry.Key, "reset": "true"},
		},
		SelectorFields: workflowProfileEntry.SelectorFields,
		ValueFields:    workflowProfileEntry.ValueFields,
		Current:        currentHarnessBucketedValue(resolver, sessionKey, workflowProfileEntry.Key, harness),
	})

	workflowModeEntry := registryEntryByKey(wsconfig.ItemWorkflowMode)
	workflowModeKnob := tuningKnob{
		ID:          workflowModeEntry.Key,
		Kind:        "workflow_preference",
		Description: "Choose wsflow for software development or vanilla for general tasks. Writes default to global scope. Session, project, and repo overrides are supported.",
		Writer:      tuningWriter{Tool: workflowModeEntry.WriterTool, FixedArguments: map[string]string{"key": workflowModeEntry.Key}},
		Reset: &tuningWriter{
			Tool:           workflowModeEntry.ResetTool,
			FixedArguments: map[string]string{"key": workflowModeEntry.Key, "reset": "true"},
		},
		SelectorFields: workflowModeEntry.SelectorFields,
		ValueFields:    workflowModeEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, workflowModeEntry.Key),
	}
	appendKnob(workflowModeEntry, workflowModeKnob)

	bootstrapEntry := registryEntryByKey(wsconfig.ItemBootstrapAlarm)
	appendKnob(bootstrapEntry, tuningKnob{
		ID:          "bootstrap_alarm",
		Kind:        "workflow_preference",
		Description: "Select whether the session-bootstrap staleness warning fires when this project's AGENTS.md template is behind the shipped lead-bootstrap template.",
		Writer:      tuningWriter{Tool: bootstrapEntry.WriterTool, FixedArguments: map[string]string{"key": bootstrapEntry.Key}},
		Reset: &tuningWriter{
			Tool:           bootstrapEntry.ResetTool,
			FixedArguments: map[string]string{"key": bootstrapEntry.Key, "reset": "true"},
		},
		ValueFields: bootstrapEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, wsconfig.ItemBootstrapAlarm),
	})

	excludesEntry := registryEntryByKey(wslockremote.SyncExcludesConfigKey)
	appendKnob(excludesEntry, tuningKnob{
		ID: excludesEntry.Key, Kind: "workflow_preference",
		Description: excludesEntry.ValueFields[0].Description,
		Writer:      tuningWriter{Tool: excludesEntry.WriterTool, FixedArguments: map[string]string{"key": excludesEntry.Key}},
		Reset:       &tuningWriter{Tool: excludesEntry.ResetTool, FixedArguments: map[string]string{"key": excludesEntry.Key, "reset": "true"}},
		ValueFields: excludesEntry.ValueFields, Current: currentWorkflowPreference(resolver, sessionKey, excludesEntry.Key),
	})
	for _, key := range []string{wslockremote.ProfilesConfigKey, wslockremote.DiskGuardsConfigKey} {
		remoteEntry := registryEntryByKey(key)
		appendKnob(remoteEntry, tuningKnob{
			ID: remoteEntry.Key, Kind: "workflow_preference",
			Description: remoteEntry.ValueFields[0].Description,
			Writer:      tuningWriter{Tool: remoteEntry.WriterTool, FixedArguments: map[string]string{"key": remoteEntry.Key}},
			Reset:       &tuningWriter{Tool: remoteEntry.ResetTool, FixedArguments: map[string]string{"key": remoteEntry.Key, "reset": "true"}},
			ValueFields: remoteEntry.ValueFields,
			Current:     currentWorkflowPreference(resolver, sessionKey, remoteEntry.Key),
		})
	}

	raceEntry := raceGroupMaxSiblingsKey.entry()
	appendKnob(raceEntry, tuningKnob{
		ID: raceEntry.Key, Kind: "workflow_preference", Description: raceGroupMaxSiblingsKey.Description,
		Writer:         tuningWriter{Tool: raceEntry.WriterTool, FixedArguments: map[string]string{"key": raceEntry.Key}},
		Reset:          &tuningWriter{Tool: raceEntry.ResetTool, FixedArguments: map[string]string{"key": raceEntry.Key, "reset": "true"}},
		SelectorFields: raceEntry.SelectorFields, ValueFields: raceEntry.ValueFields,
		Current: currentWorkflowPreference(resolver, sessionKey, raceEntry.Key),
	})

	gitRootsEntry := registryEntryByKey(wsconfig.ItemAgentGitSearchRoots)
	appendKnob(gitRootsEntry, tuningKnob{
		ID:          gitRootsEntry.Key,
		Kind:        "workflow_preference",
		Description: "Extra directories the read-only git.search tool of a hosted agent conversation may read, beyond the project roots of the sessions the dashboard saw on this machine in the last 7 days: absolute paths joined with the platform path-list separator (: on POSIX, ; on Windows). A repository at or inside one of them is readable; a relative or missing entry is ignored, and git.search names it when it lists its roots. Unset (builtin) adds none. Global-only.",
		Writer:      tuningWriter{Tool: gitRootsEntry.WriterTool, FixedArguments: map[string]string{"key": gitRootsEntry.Key}},
		Reset: &tuningWriter{
			Tool:           gitRootsEntry.ResetTool,
			FixedArguments: map[string]string{"key": gitRootsEntry.Key, "reset": "true"},
		},
		ValueFields: gitRootsEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, gitRootsEntry.Key),
	})

	tierAliasesEntry := registryEntryByKey(wsconfig.ItemAgentTierAliases)
	appendKnob(tierAliasesEntry, tuningKnob{
		ID:          tierAliasesEntry.Key,
		Kind:        "workflow_preference",
		Description: "Deprecated: agent.tier_routing user nodes and bundles replace it. Your own names for agent.spawn tiers: whitespace-separated name=<harness>.<tier> pairs, for example \"mockup=werk.large quick=claude.small\", with tier small, medium, large, or xlarge. agent.spawn takes an alias as its tier, and agent.tiers lists each alias with the model it resolves to now. A name has no dot; a write that does not parse is refused. Unset (builtin) defines none. Global-only.",
		Writer:      tuningWriter{Tool: tierAliasesEntry.WriterTool, FixedArguments: map[string]string{"key": tierAliasesEntry.Key}},
		Reset: &tuningWriter{
			Tool:           tierAliasesEntry.ResetTool,
			FixedArguments: map[string]string{"key": tierAliasesEntry.Key, "reset": "true"},
		},
		ValueFields: tierAliasesEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, tierAliasesEntry.Key),
	})

	exposeEntry := registryEntryByKey(wsconfig.ItemAgentTierRoutingExpose)
	appendKnob(exposeEntry, tuningKnob{
		ID:          exposeEntry.Key,
		Kind:        "workflow_preference",
		Description: "List your own agent.tier_routing nodes and bundles in the workflow manual (builtin off). on adds, from the next workflow-manual load, each user node as <node>:<size> and each bundle by name with its target to the manual's tier guidance, so the lead can pass them as tiers; built-in groups and playbook roles are never listed, and nothing is added while the graph has no user node or bundle. off adds nothing. Defaults to global scope.",
		Writer:      tuningWriter{Tool: exposeEntry.WriterTool, FixedArguments: map[string]string{"key": exposeEntry.Key}},
		Reset: &tuningWriter{
			Tool:           exposeEntry.ResetTool,
			FixedArguments: map[string]string{"key": exposeEntry.Key, "reset": "true"},
		},
		SelectorFields: exposeEntry.SelectorFields,
		ValueFields:    exposeEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, exposeEntry.Key),
	})

	guidanceEntry := registryEntryByKey(wsconfig.ItemAgentTierRoutingGuidance)
	appendKnob(guidanceEntry, tuningKnob{
		ID:          guidanceEntry.Key,
		Kind:        "workflow_preference",
		Description: "Your tier routing preferences in plain language, for example which tier to use for UI mockups or for quick lookups. A non-empty value is added, from the next workflow-manual load, to the manual's tier guidance. Unset (builtin) adds nothing. Defaults to global scope.",
		Writer:      tuningWriter{Tool: guidanceEntry.WriterTool, FixedArguments: map[string]string{"key": guidanceEntry.Key}},
		Reset: &tuningWriter{
			Tool:           guidanceEntry.ResetTool,
			FixedArguments: map[string]string{"key": guidanceEntry.Key, "reset": "true"},
		},
		SelectorFields: guidanceEntry.SelectorFields,
		ValueFields:    guidanceEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, guidanceEntry.Key),
	})

	rejectEntry := registryEntryByKey(wsconfig.ItemAgentRejectBareSpawnTier)
	appendKnob(rejectEntry, tuningKnob{
		ID:          rejectEntry.Key,
		Kind:        "workflow_preference",
		Description: rejectBareSpawnTierKey.Description,
		Writer:      tuningWriter{Tool: rejectEntry.WriterTool, FixedArguments: map[string]string{"key": rejectEntry.Key}},
		Reset: &tuningWriter{
			Tool:           rejectEntry.ResetTool,
			FixedArguments: map[string]string{"key": rejectEntry.Key, "reset": "true"},
		},
		SelectorFields: rejectEntry.SelectorFields,
		ValueFields:    rejectEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, rejectEntry.Key),
	})

	dynamicEntry := registryEntryByKey(wsconfig.ItemAgentTierRoutingDynamic)
	appendKnob(dynamicEntry, tuningKnob{
		ID:          dynamicEntry.Key,
		Kind:        "workflow_preference",
		Description: tierRoutingDynamicHelp,
		Writer:      tuningWriter{Tool: dynamicEntry.WriterTool, FixedArguments: map[string]string{"key": dynamicEntry.Key}},
		Reset: &tuningWriter{
			Tool:           dynamicEntry.ResetTool,
			FixedArguments: map[string]string{"key": dynamicEntry.Key, "reset": "true"},
		},
		SelectorFields: dynamicEntry.SelectorFields,
		ValueFields:    dynamicEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, dynamicEntry.Key),
	})

	for _, declared := range []declaredConfigKey{fsReadConfinementKey, fsPipeEnabledKey, prepareModeKey, prepareTimeoutSecKey} {
		entry := registryEntryByKey(declared.Key)
		appendKnob(entry, tuningKnob{
			ID:          entry.Key,
			Kind:        "workflow_preference",
			Description: declared.Description,
			Writer:      tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
			Reset: &tuningWriter{
				Tool:           entry.ResetTool,
				FixedArguments: map[string]string{"key": entry.Key, "reset": "true"},
			},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        currentWorkflowPreference(resolver, sessionKey, entry.Key),
		})
	}

	appendCompactionTuningKnobs(resolver, sessionKey, harness, appendKnob, registries...)

	// agent.tiny and agent.tier_routing_dynamic_classifier are deprecated:
	// their registry rows stay for direct legacy config.tune/config.get, but
	// they carry no active tuning knob (HideFromDiscovery excludes them from
	// config.list and lead-tune). Only the pre-router compatibility key keeps
	// its knob here.
	preRouterEntry := registryEntryByKey(wsconfig.ItemAgentUserMessagePreRouter)
	appendKnob(preRouterEntry, tuningKnob{
		ID: preRouterEntry.Key, Kind: "workflow_preference", Description: userMessagePreRouterKey.Description,
		Writer:      tuningWriter{Tool: preRouterEntry.WriterTool, FixedArguments: map[string]string{"key": preRouterEntry.Key}},
		Reset:       &tuningWriter{Tool: preRouterEntry.ResetTool, FixedArguments: map[string]string{"key": preRouterEntry.Key, "reset": "true"}},
		ValueFields: preRouterEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, preRouterEntry.Key),
	})

	childWaitingEntry := registryEntryByKey(wsconfig.ItemAgentChildWaitingDays)
	appendKnob(childWaitingEntry, tuningKnob{
		ID:          childWaitingEntry.Key,
		Kind:        "workflow_preference",
		Description: fmt.Sprintf("Days a spawned child agent may stay asleep with no turn after its last activity before the dashboard daemon deletes it and its own children. A whole number, at least 1; builtin %d. The daemon reads it once per start. Global-only.", wsagent.DefaultChildWaitingDays),
		Writer:      tuningWriter{Tool: childWaitingEntry.WriterTool, FixedArguments: map[string]string{"key": childWaitingEntry.Key}},
		Reset: &tuningWriter{
			Tool:           childWaitingEntry.ResetTool,
			FixedArguments: map[string]string{"key": childWaitingEntry.Key, "reset": "true"},
		},
		ValueFields: childWaitingEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, childWaitingEntry.Key),
	})

	disabledHarnessesEntry := registryEntryByKey(wsconfig.ItemAgentDisabledHarnesses)
	appendKnob(disabledHarnessesEntry, tuningKnob{
		ID:          disabledHarnessesEntry.Key,
		Kind:        "workflow_preference",
		Description: "Canonical comma-separated builtin harness names disabled on this machine, for example \"claude,codex\". Disabled harnesses are hidden from pickers and tier routing and cannot start new turns, spawns, or sessions until re-enabled. Empty or reset enables every harness; at least one lead-capable harness must remain enabled. Global-only.",
		Writer:      tuningWriter{Tool: disabledHarnessesEntry.WriterTool, FixedArguments: map[string]string{"key": disabledHarnessesEntry.Key}},
		Reset: &tuningWriter{
			Tool:           disabledHarnessesEntry.ResetTool,
			FixedArguments: map[string]string{"key": disabledHarnessesEntry.Key, "reset": "true"},
		},
		ValueFields: disabledHarnessesEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, disabledHarnessesEntry.Key),
	})

	keepAwakeEntry := registryEntryByKey(wsconfig.ItemAgentKeepAwakeDuringTurns)
	appendKnob(keepAwakeEntry, tuningKnob{
		ID:          keepAwakeEntry.Key,
		Kind:        "workflow_preference",
		Description: keepAwakeDuringTurnsHelp,
		Writer:      tuningWriter{Tool: keepAwakeEntry.WriterTool, FixedArguments: map[string]string{"key": keepAwakeEntry.Key}},
		Reset: &tuningWriter{
			Tool:           keepAwakeEntry.ResetTool,
			FixedArguments: map[string]string{"key": keepAwakeEntry.Key, "reset": "true"},
		},
		ValueFields: keepAwakeEntry.ValueFields,
		Current:     currentWorkflowPreference(resolver, sessionKey, keepAwakeEntry.Key),
	})

	sageReviewEntry := registryEntryByKey(wsconfig.ItemSageReview)
	appendKnob(sageReviewEntry, tuningKnob{
		ID:          sageReviewEntry.Key,
		Kind:        "sage_review",
		Description: "Completeness review at actionable ready/ promotion (builtin auto). auto requires one completeness-reviewer pass before the ticket reaches ready/; ask asks the user whether to run it; off skips it. Cost: one medium-tier reviewer (builtin tier) per promotion. Lowering it loses the independent check that the ticket's facts, phases, and verification are complete enough for a worker to run without stopping; those gaps then surface mid-implementation. It does not govern the design stage; see sage_review_design.",
		Writer:      tuningWriter{Tool: sageReviewEntry.WriterTool, FixedArguments: map[string]string{"key": sageReviewEntry.Key}},
		Reset: &tuningWriter{
			Tool:           sageReviewEntry.ResetTool,
			FixedArguments: map[string]string{"key": sageReviewEntry.Key, "reset": "true"},
		},
		SelectorFields: sageReviewEntry.SelectorFields,
		ValueFields:    sageReviewEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, sageReviewEntry.Key),
	})

	sageReviewDesignEntry := registryEntryByKey(wsconfig.ItemSageReviewDesign)
	appendKnob(sageReviewDesignEntry, tuningKnob{
		ID:          sageReviewDesignEntry.Key,
		Kind:        "sage_review",
		Description: "Design review at actionable ready/ promotion (builtin auto). auto requires one design-reviewer pass before the ticket reaches ready/; ask asks the user whether to run it; off skips it. Cost: one large-tier reviewer (builtin tier) per promotion. Lowering it loses an independent challenge of the ticket's decisions before implementation; a flawed design then surfaces in code review or after merge, where changing it costs more. Epic design review runs whenever it is invoked, regardless of this knob.",
		Writer:      tuningWriter{Tool: sageReviewDesignEntry.WriterTool, FixedArguments: map[string]string{"key": sageReviewDesignEntry.Key}},
		Reset: &tuningWriter{
			Tool:           sageReviewDesignEntry.ResetTool,
			FixedArguments: map[string]string{"key": sageReviewDesignEntry.Key, "reset": "true"},
		},
		SelectorFields: sageReviewDesignEntry.SelectorFields,
		ValueFields:    sageReviewDesignEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, sageReviewDesignEntry.Key),
	})

	autoAckEntry := registryEntryByKey(wsconfig.ItemTicketReviewAutoAck)
	appendKnob(autoAckEntry, tuningKnob{
		ID:          autoAckEntry.Key,
		Kind:        "workflow_preference",
		Description: "Open Decision Queue confirmation of review-raised items during ticket settlement (builtin on). on lets the ticket-handler confirm, on its own judgment, an announced default or technical decision raised by a fact-populator decision gap or by a reviewer issue marked autonomous, and list it as auto-confirmed in the round's settlement report; policy questions, reversals, and reviewer issues marked missing are still asked. off asks the caller to confirm every such item, adding one caller round trip before ready/ promotion. Takes effect at the next ticket-handler playbook read or render.",
		Writer:      tuningWriter{Tool: autoAckEntry.WriterTool, FixedArguments: map[string]string{"key": autoAckEntry.Key}},
		Reset: &tuningWriter{
			Tool:           autoAckEntry.ResetTool,
			FixedArguments: map[string]string{"key": autoAckEntry.Key, "reset": "true"},
		},
		SelectorFields: autoAckEntry.SelectorFields,
		ValueFields:    autoAckEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, autoAckEntry.Key),
	})

	reviewPhaseEntry := registryEntryByKey(wsconfig.ItemReviewPhase)
	appendKnob(reviewPhaseEntry, tuningKnob{
		ID:          reviewPhaseEntry.Key,
		Kind:        "workflow_preference",
		Description: "The ticket worker's per-phase independent code review. lite (builtin) runs medium-tier correctness/test and performance reviewers in parallel for one pass per phase (skip performance for docs, tickets, localization tables, or static notes without runtime code/assets); full runs correctness, fit, test, and performance reviewers in parallel at large with a second round that verifies the fixes; off runs none, leaving the pre-merge range review as the integration net. Lowering it moves defect discovery to that range review, where a fix costs another worker cycle; full adds fit review and the fix-verification round that lite lacks. A lead's session value reaches the workers it spawns. An explicit policy.review.override of single or partitioned wins over every value.",
		Writer:      tuningWriter{Tool: reviewPhaseEntry.WriterTool, FixedArguments: map[string]string{"key": reviewPhaseEntry.Key}},
		Reset: &tuningWriter{
			Tool:           reviewPhaseEntry.ResetTool,
			FixedArguments: map[string]string{"key": reviewPhaseEntry.Key, "reset": "true"},
		},
		SelectorFields: reviewPhaseEntry.SelectorFields,
		ValueFields:    reviewPhaseEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, reviewPhaseEntry.Key),
	})

	langEntry := registryEntryByKey(wsconfig.ItemWorkflowLang)
	appendKnob(langEntry, tuningKnob{
		ID:          langEntry.Key,
		Kind:        "workflow_preference",
		Description: "The user's conversation language, as a language name (for example Korean). It sets the language of lead responses and of user-facing summaries an adapter produces. Unset (builtin) binds no language: the lead answers in the language the user writes in. Defaults to global scope, since language is a cross-project preference.",
		Writer:      tuningWriter{Tool: langEntry.WriterTool, FixedArguments: map[string]string{"key": langEntry.Key}},
		Reset: &tuningWriter{
			Tool:           langEntry.ResetTool,
			FixedArguments: map[string]string{"key": langEntry.Key, "reset": "true"},
		},
		SelectorFields: langEntry.SelectorFields,
		ValueFields:    langEntry.ValueFields,
		Current:        currentWorkflowPreference(resolver, sessionKey, langEntry.Key),
	})

	preferences, err := resolver.ListScalars(sessionKey, wsconfig.PreferencePrefix)
	if err != nil {
		return tuningCatalog{}, err
	}
	preferenceEntry := preferenceKnobEntry("preference.<slot>")
	appendKnob(preferenceEntry, tuningKnob{
		ID:             preferenceEntry.Key,
		Kind:           "user_preference",
		Description:    "Named standing preferences. Replace <slot> with a name matching ^[a-z0-9][a-z0-9_-]*$. Slots accumulate across session > project > repo > global; the first value per slot wins. An empty string hides the slot, reset removes the chosen scope's entry. The manual prints default first, then other names ascending, without labels. default falls back to the legacy UserPreferenceSection override, then the seed. workflow.lang is independent of every slot. Slots are free-form guidance, not a second delegation policy: delegation posture is set only by workflow.prefer_subagent, and an existing slot about delegation stays stored as written.",
		Writer:         tuningWriter{Tool: preferenceEntry.WriterTool, FixedArguments: map[string]string{"key": preferenceEntry.Key}},
		Reset:          &tuningWriter{Tool: preferenceEntry.ResetTool, FixedArguments: map[string]string{"key": preferenceEntry.Key, "reset": "true"}},
		SelectorFields: preferenceEntry.SelectorFields,
		ValueFields:    preferenceEntry.ValueFields,
		Current:        preferences,
	})

	reviewRules, err := resolver.ListScalars(sessionKey, wsconfig.ReviewRulePrefix)
	if err != nil {
		return tuningCatalog{}, err
	}
	reviewRuleEntry := reviewRuleKnobEntry("review.rules.<slot>")
	appendKnob(reviewRuleEntry, tuningKnob{
		ID:             reviewRuleEntry.Key,
		Kind:           "review_rules",
		Description:    "Named layered review routing rules for review-router. Replace <slot> with a name matching ^[a-z0-9][a-z0-9_-]*$. Slots accumulate across session > project > repo > global > builtin; the first value per slot wins, and writes default to project scope. An empty string hides the slot; reset removes the chosen scope's entry. Built-in slots: default_posture, high_risk, lenses, sage, sweep.",
		Writer:         tuningWriter{Tool: reviewRuleEntry.WriterTool, FixedArguments: map[string]string{"key": reviewRuleEntry.Key}},
		Reset:          &tuningWriter{Tool: reviewRuleEntry.ResetTool, FixedArguments: map[string]string{"key": reviewRuleEntry.Key, "reset": "true"}},
		SelectorFields: reviewRuleEntry.SelectorFields,
		ValueFields:    reviewRuleEntry.ValueFields,
		Current:        reviewRules,
	})

	agentTiers, err := currentAgentTierMappings(configOpts)
	if err != nil {
		return tuningCatalog{}, err
	}
	agentsTierEntry := registryEntryByKey("agents.tier")
	appendKnob(agentsTierEntry, tuningKnob{
		ID:             "agents.tier",
		Kind:           "model_tier",
		Description:    "Map a capability tier (small, medium, large, xlarge) to the backend/model that every delegate rendered at that tier launches with, per harness, in project or global scope. The builtin design reviewer runs at large and the lite phase reviewer and completeness reviewer at medium; the ticket worker's tier follows its route's risk. A cheaper model at a tier lowers the cost of all work at that tier and loses capability on it. Reset takes only value.tier and removes the selected scope's harness leaf.",
		Writer:         tuningWriter{Tool: agentsTierEntry.WriterTool, FixedArguments: map[string]string{"key": "agents.tier"}},
		Reset:          &tuningWriter{Tool: agentsTierEntry.ResetTool, FixedArguments: map[string]string{"key": "agents.tier", "reset": "true"}},
		SelectorFields: agentsTierEntry.SelectorFields,
		ValueFields:    agentsTierEntry.ValueFields,
		Current:        agentTiers,
	})

	profileEntry := worktreeProfileKnobEntry("<name>")
	profileKnob := tuningKnob{
		ID:          profileEntry.Key,
		Kind:        "worktree_profile",
		Description: "One worktree profile per key: the pool partition and lifecycle worktree.acquire(profile: <name>) provisions. A pooled worktree is reused only by an acquire naming the same profile. The value is a whole profile object (value_schema); a higher scope replaces a lower scope's profile of the same name, with no field merge. Builtins: full (plain checkout) and housekeeping (cone sparse of ai-docs). Hooks run as argv arrays from any scope, so a repo-scope profile carries commands the repository's scripts provide; each runs under a 10-minute timeout. post_provision runs when a worktree enters the profile, post_acquire on every acquire, pre_release before release hygiene, pre_remove before worktree.remove. A failing post_provision or post_acquire quarantines the worktree (never reused; worktree.remove clears it); a failing pre_release or pre_remove fails that call and leaves the worktree as it was. current lists every resolved profile with the scope and file it came from.",
		Writer:      tuningWriter{Tool: profileEntry.WriterTool, FixedArguments: map[string]string{"key": profileEntry.Key}},
		Reset: &tuningWriter{
			Tool:           profileEntry.ResetTool,
			FixedArguments: map[string]string{"key": profileEntry.Key, "reset": "true"},
		},
		SelectorFields: profileEntry.SelectorFields,
		ValueFields:    profileEntry.ValueFields,
		ValueSchema:    worktreeProfileValueSchema(),
		RepoMember:     "structured_overrides",
	}
	if profiles, err := resolveWorktreeProfiles(resolver); err != nil {
		profileKnob.Error = err.Error()
	} else {
		profileKnob.Current = profiles
	}
	appendKnob(profileEntry, profileKnob)

	appendKnob(tierRoutingBadgesTuningKnob(configOpts))
	appendKnob(tierRoutingTierBadgesTuningKnob(configOpts))
	appendKnob(agentProfileTuningKnob(resolver, registries...))
	appendKnob(tierRoutingTuningKnobIn(rsrcRoot, configOpts, tierCtx, registries...))

	for _, k := range []declaredConfigKey{worktreeNudgeStaleDaysKey, worktreeNudgePreservedGBKey} {
		entry := k.entry()
		appendKnob(entry, tuningKnob{
			ID:          entry.Key,
			Kind:        "worktree_nudge",
			Description: k.Description + " Value: " + k.domain() + "; builtin " + k.Default + ".",
			Writer:      tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
			Reset: &tuningWriter{
				Tool:           entry.ResetTool,
				FixedArguments: map[string]string{"key": entry.Key, "reset": "true"},
			},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        currentWorkflowPreference(resolver, sessionKey, entry.Key),
		})
	}
	for _, k := range append(append([]declaredConfigKey{commitProvenanceKey}, gitMergeSizeKeys...), reviewWatermarkKeys...) {
		kind := "git_merge_size"
		if k.Key == wsconfig.ItemGitCommitProvenance {
			kind = "git_commit_provenance"
		}
		if strings.HasPrefix(k.Key, "review.") {
			kind = "review_watermark"
		}
		entry := k.entry()
		appendKnob(entry, tuningKnob{
			ID:          entry.Key,
			Kind:        kind,
			Description: k.Description + " Value: " + k.domain() + "; builtin " + strconv.Quote(k.Default) + ".",
			Writer:      tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
			Reset: &tuningWriter{
				Tool:           entry.ResetTool,
				FixedArguments: map[string]string{"key": entry.Key, "reset": "true"},
			},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        currentWorkflowPreference(resolver, sessionKey, entry.Key),
		})
	}
	for _, k := range append(werkWebSearchKeys, werkWebResearchKeys...) {
		entry := k.entry()
		appendKnob(entry, tuningKnob{
			ID:          entry.Key,
			Kind:        "web_search",
			Description: k.Description + " Value: " + k.domain() + "; builtin " + strconv.Quote(k.Default) + ".",
			Writer:      tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
			Reset: &tuningWriter{
				Tool:           entry.ResetTool,
				FixedArguments: map[string]string{"key": entry.Key, "reset": "true"},
			},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        currentWorkflowPreference(resolver, sessionKey, entry.Key),
		})
	}

	supervisorEntry := registryEntryByKey(wsconfig.ItemAgentWorkerSupervisor)
	appendKnob(supervisorEntry, tuningKnob{
		ID:          supervisorEntry.Key,
		Kind:        "worker_supervisor",
		Description: "Two-stage worker supervisor (builtin off), per harness of the watched worker. on lets the dashboard daemon check a spawned worker whose turn has run past 10 minutes, at most every 15 minutes: a small triage model answers OK or WATCH, and only WATCH escalates at once to a medium model that may alert the parent lead about over-verification or a polling loop. OK sends nothing, and the worker itself is never steered. A write lands in the session's harness bucket unless harness names another (* for every harness), and in project scope unless scope names repo or global. A read takes the worker's harness bucket, then the * bucket, then the bare key. The stage models route through the worker-supervisor-triage and worker-supervisor-alert roles of agent.tier_routing. Cost: up to one small call per watched long turn every 15 minutes, plus one medium call per WATCH.",
		Writer:      tuningWriter{Tool: supervisorEntry.WriterTool, FixedArguments: map[string]string{"key": supervisorEntry.Key}},
		Reset: &tuningWriter{
			Tool:           supervisorEntry.ResetTool,
			FixedArguments: map[string]string{"key": supervisorEntry.Key, "reset": "true"},
		},
		SelectorFields: supervisorEntry.SelectorFields,
		ValueFields:    supervisorEntry.ValueFields,
		Current:        currentHarnessBucketedValue(resolver, sessionKey, supervisorEntry.Key, harness),
	})
	for _, k := range workerSupervisorKeys {
		entry := k.entry()
		appendKnob(entry, tuningKnob{
			ID:          entry.Key,
			Kind:        "worker_supervisor",
			Description: k.Description + " Value: " + k.domain() + "; builtin " + strconv.Quote(k.Default) + ".",
			Writer:      tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
			Reset: &tuningWriter{
				Tool:           entry.ResetTool,
				FixedArguments: map[string]string{"key": entry.Key, "reset": "true"},
			},
			SelectorFields: entry.SelectorFields,
			ValueFields:    entry.ValueFields,
			Current:        currentWorkflowPreference(resolver, sessionKey, entry.Key),
		})
	}

	for _, k := range slices.Concat([]declaredConfigKey{computerUsePathKey, computerUseMirrorKey, codexAppServerMultiplexerKey}, codeIndexKeys) {
		kind := "computer_use"
		entry := k.entry()
		switch {
		case k.Key == wsconfig.ItemCodexAppServerMultiplexer:
			kind = "hosted"
		case strings.HasPrefix(k.Key, "code_index."):
			kind = "code_index"
		}
		appendKnob(entry, tuningKnob{
			ID: entry.Key, Kind: kind, Description: k.Description,
			Writer:         tuningWriter{Tool: entry.WriterTool, FixedArguments: map[string]string{"key": entry.Key}},
			Reset:          &tuningWriter{Tool: entry.ResetTool, FixedArguments: map[string]string{"key": entry.Key, "reset": "true"}},
			SelectorFields: entry.SelectorFields, ValueFields: entry.ValueFields,
			Current: currentWorkflowPreference(resolver, sessionKey, entry.Key),
		})
	}
	return catalog, nil
}

// agentsTierTuneResult preserves the existing full-config response and adds
// diagnostics only for this compound writer.
