package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsdo"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wsredact"
)

var doExecutionSeq atomic.Uint64

// doAuditRunID is a per-process nonce that keeps the audit IDs of ws/do inner
// calls unique across daemon restarts, where doExecutionSeq starts over.
var doAuditRunID = sync.OnceValue(func() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
})

// doInnerAuditID is the audit envelope ID of one ws/do inner call's call or
// result record. The call_id ("do-<seq>-<step>") pairs the two; the ID names
// each record on its own, so transcript reads and cursors can address it.
func doInnerAuditID(seq uint64, step int, kind wsaudit.Kind) string {
	tag := "call"
	if kind != wsaudit.KindToolCall {
		tag = "result"
	}
	return fmt.Sprintf("do/%s/%d-%d#%s", doAuditRunID(), seq, step, tag)
}

// doCallState belongs to one serialized ws/do invocation and is never persisted.
type doCallState struct {
	id, script     string
	approved       bool
	refusal        error
	prepareWarning string
	prepareRefused bool
	callerKey      string
	caller         sessionEntry
	callerFound    bool
	// Only static preflight uses this bounded, per-key snapshot. Runtime gates
	// always read storage again, even for a key checked earlier in this script.
	preparePreflight  map[string]prepareGateLedger
	fsReadDiagnostics fsReadDiagnostics
}

// doUnknown marks statically named properties whose values need runtime checks.
type doUnknown struct{}

func shouldAutoInjectJSONFormat(canonical string) bool {
	meta, ok := ToolCatalogMetadata(canonical)
	if !ok || meta.ReturnType == "" || meta.ReturnType == "string" {
		return false
	}
	if meta.HasFormatParam {
		return formatSchemaAcceptsJSON(toolInputSchema(canonical))
	}
	// compact advertises no format (zero-arg lever) but still accepts it as a
	// hidden T0 alias; keep Code Mode returning its advertised result object.
	return canonical == "compact" && isCompactHiddenAlias("format")
}

func formatSchemaAcceptsJSON(schema map[string]any) bool {
	props, _ := schema["properties"].(map[string]any)
	raw, ok := props["format"]
	return ok && doSchemaValueError("json", catalogSchemaMap(raw)) == ""
}

func blankDoArgument(value any) bool {
	if value == nil {
		return true
	}
	str, ok := value.(string)
	return ok && strings.TrimSpace(str) == ""
}

func doMissingSessionKeyRefusal(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) < 2 || !strings.HasSuffix(lines[0], ": invalid arguments; the tool did not run.") {
		return false
	}
	const missingPrefix = "missing required: "
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, missingPrefix) {
			continue
		}
		for _, key := range strings.Split(strings.TrimPrefix(line, missingPrefix), ",") {
			if strings.TrimSpace(key) == "session_key" {
				return true
			}
		}
	}
	return false
}

func doOuterSessionKeyGuidance(text, outerKey string) string {
	if strings.TrimSpace(outerKey) != "" || !doMissingSessionKeyRefusal(text) {
		return text
	}
	return text + "\nPass caller session_key on the outer ws/do call."
}

func doArguments(canonical string, args map[string]any, outerKey string) map[string]any {
	args = maps.Clone(args)
	if args == nil {
		args = map[string]any{}
	}
	// fs.write/fs.edit declare no session_key, but the split-base guard needs
	// the caller key to refuse a relative path that would land in another root.
	// invokeDoTool removes it again before the write itself.
	if blankDoArgument(args["session_key"]) && strings.TrimSpace(outerKey) != "" &&
		(toolDeclaresSessionKey(canonical) || canonical == "fs.write" || canonical == "fs.edit") {
		args["session_key"] = outerKey
	}
	if blankDoArgument(args["format"]) && shouldAutoInjectJSONFormat(canonical) {
		args["format"] = "json"
		if canonical == "agent.list" {
			if _, selected := args["full"]; !selected {
				args["full"] = false
			}
		}
	}
	// Inner reads carry wsdo.CallBudget on ctx (invokeDoTool) instead of a
	// smaller injected max_bytes, so fs.read stays lossless up to 4 MiB.
	return args
}

// strictDoArguments checks known keys and literals in preflight, and the whole
// object at runtime. Direct tools/call retains its handler-guided exceptions.
func strictDoArguments(name string, arguments map[string]any, required bool) string {
	schema := toolInputSchema(name)
	if schema == nil {
		return "unknown tool: " + name
	}
	properties, _ := schema["properties"].(map[string]any)
	args := maps.Clone(arguments)
	harvestToolSummary(args, properties)
	var problems []string
	keys := slices.Sorted(maps.Keys(args))
	for _, key := range keys {
		if slices.Contains(handlerOwnedArguments[name], key) {
			hint := "adapter-only argument; not permitted in ws/do scripts"
			switch key {
			case "spec_stem":
				hint = "retired argument; use ticket_stem or stem as declared by the schema"
			case "sparse_paths":
				hint = "retired argument; use profile"
			case "payload":
				hint = "retired argument; use commands"
			case "kind", "match_in":
				hint = "retired argument; symbol search moved to code.symbols"
			}
			problems = append(problems, formatStrictDoProblem(key, hint))
			continue
		}
		property, declared := properties[key]
		if !declared {
			allowed := key == "session_key" || name == "compact" && isCompactHiddenAlias(key) ||
				key == "context" && (name == "playbook.read" || name == "playbook.render") ||
				name == "playbook.render" && key == "tier_override" ||
				name == "exec.locked" && key == "lane"
			if schemaClosed(schema) && !allowed {
				shown := key
				if name == httpAuthRequestSecretTool {
					shown = httpAuthRequestArgumentName(key)
				}
				problems = append(problems, "unknown argument: "+shown)
			}
			continue
		}
		if _, unknown := args[key].(doUnknown); unknown {
			continue
		}
		validate := doSchemaValueError
		if isCurlTool(name) {
			validate = curlSchemaValueError
		}
		if reason := validate(args[key], catalogSchemaMap(property)); reason != "" {
			problems = append(problems, formatStrictDoProblem(key, reason))
		}
	}
	requiredKeys := schemaStringList(schema["required"])
	if name == "exec.shell" {
		family, refusal := execShellFamily(args)
		if refusal != "" {
			problems = append(problems, refusal)
		}
		requiredKeys = append(slices.Clone(requiredKeys), family.required)
	}
	if required {
		for _, key := range requiredKeys {
			value, present := args[key]
			if !present || key == "session_key" && blankDoArgument(value) {
				problems = append(problems, "missing required: "+key)
			}
		}
	}
	if len(problems) == 0 {
		return ""
	}
	return name + ": invalid arguments; the tool did not run.\n" + strings.Join(problems, "\n")
}

// formatStrictDoProblem formats one argument refusal line. Names ending in
// session_key use parentheses instead of ": " because wslive.ScrubSessionKeys
// rewrites "session_key: <token>" into an id:<reply-id> handle, which would
// otherwise garble diagnostic words like "adapter-only" or "expected".
func formatStrictDoProblem(key, detail string) string {
	if strings.HasSuffix(strings.ToLower(key), "session_key") {
		return key + " (" + detail + ")"
	}
	return key + ": " + detail
}

func doSchemaValueError(value any, schema map[string]any) string {
	for _, union := range []string{"anyOf", "oneOf"} {
		if branches, ok := schema[union].([]any); ok {
			for _, branch := range branches {
				if doSchemaValueError(value, catalogSchemaMap(branch)) == "" {
					return ""
				}
			}
			return "value does not match schema alternatives"
		}
	}
	typeName, _ := schema["type"].(string)
	valid := true
	switch typeName {
	case "string":
		_, valid = value.(string)
	case "number", "integer":
		n, ok := value.(float64)
		// Static literals and runtime JSON both normally use float64.
		if !ok {
			switch v := value.(type) {
			case int:
				n, ok = float64(v), true
			case int64:
				n, ok = float64(v), true
			}
		}
		valid = ok && !math.IsNaN(n) && !math.IsInf(n, 0) && (typeName != "integer" || n == math.Trunc(n))
	case "boolean":
		_, valid = value.(bool)
	case "null":
		valid = value == nil
	case "array":
		_, valid = value.([]any)
	case "object":
		_, valid = value.(map[string]any)
	}
	if !valid {
		return "expected " + typeName
	}
	if enums, present := schema["enum"]; present {
		want, _ := json.Marshal(value)
		found := false
		v := reflect.ValueOf(enums)
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				candidate, _ := json.Marshal(v.Index(i).Interface())
				found = found || string(want) == string(candidate)
			}
		}
		if !found {
			return fmt.Sprintf("expected enum %v", enums)
		}
	}
	if values, ok := value.([]any); ok {
		if items := catalogSchemaMap(schema["items"]); items != nil {
			for i, item := range values {
				if reason := doSchemaValueError(item, items); reason != "" {
					return fmt.Sprintf("item %d: %s", i, reason)
				}
			}
		}
	}
	return ""
}

func doRequest(id json.RawMessage, name string, args, meta map[string]any) request {
	raw, _ := json.Marshal(map[string]any{"name": name, "arguments": args, "_meta": meta})
	return request{ID: id, Method: "tools/call", Params: raw}
}

func doResponseText(resp response) string {
	if resp.Error != nil {
		return resp.Error.Message
	}
	result, _ := resp.Result.(map[string]any)
	content := doContentBlocks(result["content"])
	var texts []string
	for _, item := range content {
		if item.Type == "text" {
			texts = append(texts, item.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// doContentBlocks accepts both legacy text responses and the typed image union.
func doContentBlocks(value any) []contentBlock {
	switch blocks := value.(type) {
	case []contentBlock:
		return blocks
	case []map[string]string:
		result := make([]contentBlock, 0, len(blocks))
		for _, block := range blocks {
			result = append(result, contentBlock{Type: block["type"], Text: block["text"], Data: block["data"], MIMEType: block["mimeType"]})
		}
		return result
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return nil
	}
	return blocks
}

// setDoImageMeta records every image block of an inner result, independent of
// the doImages forwarding caps. The byte total is omitted when any image has
// no inline payload, since a partial sum would read as the whole.
func setDoImageMeta(meta map[string]any, blocks []contentBlock) {
	count, size, allInline := 0, 0, true
	for _, block := range blocks {
		if block.Type != "image" {
			continue
		}
		count++
		if block.Data == "" {
			allInline = false
			continue
		}
		size += len(block.Data)
	}
	if count == 0 {
		return
	}
	meta[wsaudit.MetaImageCount] = count
	if allInline {
		meta[wsaudit.MetaImageBytes] = size
	}
}

const doMaxImages = 4
const doMaxImageBytes = 12 << 20

// Images travel only on the outer MCP response, never through JS values or traces.
// This collector belongs to one Run, whose tool invocations are serialized.
type doImages struct {
	blocks []contentBlock
	bytes  int64
}

func (images *doImages) collect(resp response) {
	if images == nil || len(images.blocks) == doMaxImages {
		return
	}
	result, _ := resp.Result.(map[string]any)
	for _, block := range doContentBlocks(result["content"]) {
		if len(images.blocks) == doMaxImages {
			break
		}
		if block.Type != "image" || block.Data == "" || !strings.HasPrefix(block.MIMEType, "image/") {
			continue
		}
		remaining := int64(doMaxImageBytes) - images.bytes
		// Bound work before decoding; decoding streams into a counter without a copy.
		if len(block.Data) > base64.StdEncoding.EncodedLen(int(remaining)) {
			continue
		}
		n, err := io.Copy(io.Discard, io.LimitReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(block.Data)), remaining+1))
		if err != nil || n == 0 || n > remaining {
			continue
		}
		images.blocks = append(images.blocks, block)
		images.bytes += n
	}
}

func (images *doImages) appendTo(resp response) response {
	if len(images.blocks) == 0 {
		return resp
	}
	result, _ := resp.Result.(map[string]any)
	result["content"] = append(doContentBlocks(result["content"]), images.blocks...)
	return resp
}

func (s *Server) handleDo(ctx context.Context, id json.RawMessage, args, meta map[string]any, callerKey string, caller sessionEntry, callerFound bool) response {
	code, ok := args["code"].(string)
	if !ok {
		return toolErrorTextResponse(id, "do: code must be a string")
	}
	seq := doExecutionSeq.Add(1)
	outerID, _ := meta[mcpframe.ToolCallIDMeta].(string)
	if strings.TrimSpace(outerID) == "" {
		outerID = fmt.Sprintf("do-%d", seq)
	}
	callState := &doCallState{id: outerID, script: code, callerKey: callerKey, caller: caller, callerFound: callerFound}
	var blobs map[string]string
	if raw, present := args["blobs"]; present {
		values, ok := raw.(map[string]any)
		if !ok {
			return toolErrorTextResponse(id, "do: blobs must be an object of strings")
		}
		blobs = make(map[string]string, len(values))
		for key, value := range values {
			text, ok := value.(string)
			if !ok {
				return toolErrorTextResponse(id, "do: blobs value must be a string: "+key)
			}
			blobs[key] = text
		}
	}
	descriptor := s.connectionDescriptor()
	// Recognize a config fault so static admission can return its structured
	// refusal. Healthy off mode defines neither pipeline spelling.
	pipeEnabled, pipeErr := s.fsPipeEnabled()
	paths, underscore := doStaticPaths(descriptor, pipeEnabled || pipeErr != nil)
	if !s.prepareEnabled(callerKey) {
		paths = slices.DeleteFunc(paths, func(path string) bool {
			return doPathCanonical(descriptor.aliases, underscore, path) == prepareTool
		})
	}
	var stateBridge wsdo.StateBridge
	if callerFound && strings.TrimSpace(callerKey) != "" {
		stateBridge = &doStateBridge{server: s, callerKey: callerKey, caller: caller}
	}
	images := &doImages{}
	// Per-invocation schema cache, populated only on refusal: repeated
	// failing sites for the same tool reuse one guidance value; clean calls
	// never pay the marshal. The formatter dedups appendix entries by tool.
	schemaCache := map[string]*wsdo.InputSchema{}
	schemaFor := func(canonical string) *wsdo.InputSchema {
		if schema, ok := schemaCache[canonical]; ok {
			return schema
		}
		schema := toolInputSchemaGuidance(canonical, s.runtimeNamespace())
		schemaCache[canonical] = schema
		return schema
	}
	trace, _ := args["trace"].(bool)
	// splitStaticRefusal captures the exact typed split-base refusal text
	// when static preflight refuses a literal call. It is filled only from
	// the response marker (never substring matching); a static refusal
	// surfaces it verbatim at the response boundary below.
	var splitStaticRefusal string
	var prepareStaticRefused bool
	// sanitizeKeys holds the session keys this execution has seen, for the
	// error and trace hook. Invoke calls are serialized, so no lock is needed.
	const maxSanitizeKeys = 64
	var sanitizeKeys []string
	if callerKey != "" {
		sanitizeKeys = append(sanitizeKeys, callerKey)
	}
	result := wsdo.Run(ctx, wsdo.RunOptions{
		Trace: trace,
		Sanitize: func(text string) string {
			return s.maskDoSecrets(text, sanitizeKeys...)
		},
		Code: code, Blobs: blobs, ToolPaths: paths, Limits: s.doLimits, StateBridge: stateBridge,
		StaticCheck: func(site wsdo.ToolCallSite) []wsdo.Diagnostic {
			canonical := doPathCanonical(descriptor.aliases, underscore, site.Path)
			static := map[string]any{}
			for _, key := range site.StaticKeys {
				static[key] = doUnknown{}
			}
			maps.Copy(static, site.LiteralProps)
			static = doArguments(canonical, static, callerKey)
			// (6534) The split-base guard needs typed knowledge that JSON
			// cannot carry: a doUnknown sentinel marshaled through
			// doRequest decodes as an empty object, so a dynamic profile or
			// mode would read as malformed instead of unproven and a proven
			// relative cwd would wrongly refuse at preflight. The guard
			// therefore reads a guard-only view (doSplitBaseGuardArgs)
			// carried in-process via dispatchOptions, while normal
			// preflight auth/schema keeps the true partial shape in static
			// with no injected keys. Proven final literals (including
			// literals after a spread) stay literal in the guard view and
			// still refuse here; unknown shapes defer to the runtime guard
			// on actual values.
			guardArgs := doSplitBaseGuardArgs(canonical, static, site)
			// The prepare spill-read exception uses this same typed path view:
			// only LiteralProps proves a final path after spreads/computed keys.
			// Never infer a dynamic path from doRequest's serialized {} sentinel.
			// Policy/unknown refusals first, without schema guidance: those
			// texts carry their own specific direction. A split-base
			// refusal is likewise schema-free: it surfaces distinctly via
			// the response marker captured below, never as generic schema
			// guidance.
			check := s.preDispatchCheckForCaller(ctx, doRequest(id, canonical, static, meta), guardArgs, callState)
			if check.splitBaseRefusal != "" {
				if splitStaticRefusal == "" {
					splitStaticRefusal = check.splitBaseRefusal
				}
				return []wsdo.Diagnostic{{Message: check.splitBaseRefusal}}
			}
			if responseIsError(check) {
				prepareStaticRefused = prepareStaticRefused || check.prepareRefusal
				return []wsdo.Diagnostic{{Message: doResponseText(check)}}
			}
			// Admitted known tool past the policy check: ArgError verbatim,
			// with this tool's schema as the corrective appendix.
			if site.ArgShape == wsdo.ArgInvalidLiteral {
				return []wsdo.Diagnostic{{Message: site.ArgError, Schema: schemaFor(canonical)}}
			}
			if refusal := strictDoArguments(canonical, static, site.ArgShape != wsdo.ArgDynamic); refusal != "" {
				return []wsdo.Diagnostic{{Message: doOuterSessionKeyGuidance(refusal, callerKey), Schema: schemaFor(canonical)}}
			}
			return nil
		},
		Invoke: func(ctx context.Context, req wsdo.CallRequest) wsdo.CallResult {
			canonical := doPathCanonical(descriptor.aliases, underscore, req.Path)
			inner := doArguments(canonical, req.Args, callerKey)
			if innerKey, _ := inner["session_key"].(string); innerKey != "" && len(sanitizeKeys) < maxSanitizeKeys && !slices.Contains(sanitizeKeys, innerKey) {
				// Track only registered hyphenated session keys: reply-id
				// handles contain no '-', so requiring '-' and a known session
				// stops bogus short keys from rewriting earlier handles
				// (exponential blowup) or garbling ordinary error text.
				if strings.Contains(innerKey, "-") {
					if _, ok := s.lookupSession(innerKey); ok {
						sanitizeKeys = append(sanitizeKeys, innerKey)
					}
				}
			}
			return s.invokeDoTool(ctx, id, meta, callerKey, seq, canonical, inner, req, callState, images)
		},
	})
	var spill wsdo.Spiller
	if result.Err == nil && result.HasValue && len(result.Formatted) > wsdo.SpillThreshold {
		spill = s.doSpiller(seq)
	}
	diagnostic := formatDoFSReadResult(&result, trace, s.doLimits, callState, spill)
	if result.StaticRefused {
		s.debugEvent("do.static_refused", map[string]any{"diagnostics": len(result.StaticDiagnostics)})
	}
	s.debugEvent("do.completed", map[string]any{"calls": len(result.Trace), "ok": result.Err == nil, "duration_ms": result.TotalMS})
	// (6532) The deferred outer registration lands once static
	// preflight has passed: on a successful run and on ordinary
	// runtime errors alike. A static refusal (StaticRefused,
	// including a static split-base literal refusal captured in
	// splitStaticRefusal) or a typed runtime split-base refusal
	// escaping as the primary failure leaves dashboard/mailbox
	// registration untouched; executed inner calls keep their own
	// per-call registration.
	if !result.StaticRefused && !callState.prepareRefused && splitStaticRefusal == "" && result.SplitBaseRefusal == "" && callerFound && strings.TrimSpace(callerKey) != "" && caller.isTopLevelLead() && caller.companionRole == "" {
		s.dashboardTouch(callerKey, caller.root, false)
		s.ensureMailboxRegistered(caller.root)
	}
	// (6533) A typed split-base refusal surfaces EXACTLY: no generic
	// script header, line diagnostics, whitespace normalization, trace,
	// collected images, or piggyback decoration. The response marker
	// (splitBaseRefusalResponse) keeps dispatch piggyback off it.
	if result.SplitBaseRefusal != "" {
		return splitBaseRefusalResponse(id, result.SplitBaseRefusal)
	}
	if splitStaticRefusal != "" && result.StaticRefused {
		return splitBaseRefusalResponse(id, splitStaticRefusal)
	}
	if result.Err != nil {
		resp := images.appendTo(toolErrorTextResponse(id, result.Formatted))
		resp.prepareRefusal = prepareStaticRefused || callState.prepareRefused
		return appendFSReadDiagnosticText(resp, diagnostic)
	}
	resp := appendPrepareWarning(images.appendTo(toolTextResponse(id, result.Formatted, nil)), callState.prepareWarning)
	resp.prepareRefusal = callState.prepareRefused
	return appendFSReadDiagnosticText(resp, diagnostic)
}

// formatDoFSReadResult keeps confinement metadata at the outer MCP boundary,
// including caught inner failures. Reformatting reserves its bytes plus the
// independent preparation warning; it spends trace space before return space.
func formatDoFSReadResult(result *wsdo.Result, trace bool, limits wsdo.Limits, state *doCallState, spill wsdo.Spiller) string {
	// Reuse a spill path if reserving metadata requires another formatting pass.
	// In particular, never write the same large return body twice.
	var onceSpill wsdo.Spiller
	if spill != nil {
		var once sync.Once
		var path string
		var err error
		onceSpill = func(content []byte, ext string) (string, error) {
			once.Do(func() { path, err = spill(content, ext) })
			return path, err
		}
	}
	if result.Err == nil && result.HasValue && len(result.Formatted) > wsdo.SpillThreshold && onceSpill != nil {
		result.Formatted = wsdo.FormatResult(*result, trace, limits, onceSpill)
	}
	if !state.fsReadDiagnostics.active || result.SplitBaseRefusal != "" {
		return ""
	}
	defaults := wsdo.DefaultLimits()
	if limits.MaxTotalBytes == 0 {
		limits.MaxTotalBytes = defaults.MaxTotalBytes
	}
	if limits.MaxReturnBytes == 0 {
		limits.MaxReturnBytes = defaults.MaxReturnBytes
	}
	total := max(limits.MaxTotalBytes, 0)
	warningBytes := 0
	if result.Err == nil {
		// Ordinary preparation warnings are short. Bound pathological custom
		// warnings too, so they cannot consume the entire diagnostic/body budget.
		if len(state.prepareWarning) > total/2 {
			const marker = " [prepare_warning truncated]"
			state.prepareWarning = fsReadDiagnosticPrefix(state.prepareWarning, max(total/2-len(marker), 0)) + fsReadDiagnosticPrefix(marker, total/2)
		}
		warningBytes = len(state.prepareWarning)
	}
	// Use spare bytes when possible; otherwise reserve a modest fraction of a
	// custom small budget rather than letting diagnostics swallow its body.
	budget := max(total-len(result.Formatted)-warningBytes, min(fsResultBudget, total/4), min(total-warningBytes, len(fsReadDiagnosticOverflow)))
	diagnostic := state.fsReadDiagnostics.text(budget)
	remaining := max(total-warningBytes-len(diagnostic), 0)
	if len(result.Formatted) > remaining {
		limits.MaxTotalBytes = remaining
		limits.MaxReturnBytes = min(max(limits.MaxReturnBytes, 0), remaining)
		// Zero means default to wsdo; use a negative value to request no bytes.
		if remaining == 0 {
			limits.MaxTotalBytes, limits.MaxReturnBytes = -1, -1
		}
		result.Formatted = wsdo.FormatResult(*result, trace, limits, onceSpill)
	}
	return diagnostic
}

// doSplitBaseGuardArgs builds the typed guard-only argument view for one
// static site: a clone of the true partial static shape, plus a doUnknown
// sentinel for each guard-relevant key a dynamic shape cannot prove
// omitted. The prepare spill-read exception uses the same typed path proof.
// It is carried in-process (dispatchOptions.splitGuardArgs) and
// never serialized into the preflight request, so doUnknown survives as a
// Go value instead of decoding back from JSON as an empty object. A
// shape whose omission is proven (complete object literal or no argument)
// needs no injection: a missing key there is a proven omission.
func doSplitBaseGuardArgs(canonical string, static map[string]any, site wsdo.ToolCallSite) map[string]any {
	guardArgs := maps.Clone(static)
	if guardArgs == nil {
		guardArgs = map[string]any{}
	}
	if site.OmissionProven() {
		return guardArgs
	}
	for _, key := range doSplitBaseGuardKeys(canonical, static) {
		if _, present := guardArgs[key]; !present {
			guardArgs[key] = doUnknown{}
		}
	}
	return guardArgs
}

// doSplitBaseGuardKeys lists the argument keys whose omission the
// split-base guard treats as a refused shape, per guarded tool. For
// exec.shell the keys follow the argument family the static shape already
// names: a legacy shape (command/working_dir) gets only working_dir, a
// current shape (cmd/cwd) gets cwd and profile, and a shape naming both
// families gets nothing (the guard fails open on a true mixed form and
// the family/schema refusal stands). Injecting a current-family key into
// a legacy shape would manufacture a mixed form that hides a proven
// final working_dir literal. A shape naming neither family may supply
// either at runtime, so it defaults to the current family and defers on
// the unknown cwd.
func doSplitBaseGuardKeys(canonical string, static map[string]any) []string {
	switch canonical {
	case "fs.read", "fs.list", "fs.grep", "fs.glob", "code.symbols", "fs.write", "fs.edit":
		return []string{"path"}
	case "exec.shell":
		legacy, current := false, false
		for _, name := range execShellLegacyOnly {
			if _, present := static[name]; present {
				legacy = true
			}
		}
		for _, name := range execShellNewOnly {
			if _, present := static[name]; present {
				current = true
			}
		}
		switch {
		case legacy && !current:
			return []string{"working_dir"}
		case legacy && current:
			return nil
		default:
			return []string{"cwd", "profile"}
		}
	case "fs.pipe":
		return []string{"cwd"}
	case "exec.run":
		return []string{"cwd", "profile"}
	case "exec.locked":
		return []string{"cwd", "profile", "mode"}
	case "exec.spawn":
		return []string{"working_dir"}
	}
	return nil
}

func canonicalCodeModeToolName(name string) string {
	if name == "whiteboard_update" {
		return "whiteboard.update"
	}
	return name
}

// doStaticPaths is the static path set ws.do admits for one connection, plus
// the flattened-underscore spelling map that resolves admitted paths back to
// canonical names. Dotted canonical names keep their dotted paths; their
// underscore spellings join the set only when unambiguous, so identity-scheme
// connections (codex, claude) accept the ws.fs_glob names ws.doc already
// resolves through normalizeDocToolName.
func doStaticPaths(descriptor connectionDescriptor, pipeEnabled ...bool) ([]string, map[string]string) {
	pipe := len(pipeEnabled) > 0 && pipeEnabled[0]
	canonicals := make([]string, 0, len(toolCatalog))
	paths := make([]string, 0, len(toolCatalog)+1)
	for _, entry := range toolCatalog {
		if entry.Name == "fs.pipe" && !pipe {
			continue
		}
		canonicals = append(canonicals, entry.Name)
		paths = append(paths, entry.Name)
	}
	paths = append(paths, "whiteboard_update")
	if descriptor.aliases != nil {
		for alias, canonical := range descriptor.aliases.toCanonical {
			if canonical == "fs.pipe" && !pipe {
				continue
			}
			paths = append(paths, alias)
		}
	}
	admitted := make(map[string]bool, len(paths))
	for _, path := range paths {
		admitted[path] = true
	}
	underscore := underscoreToolAliases(canonicals, admitted)
	for spelling := range underscore {
		paths = append(paths, spelling)
	}
	sort.Strings(paths)
	paths = slices.Compact(paths)
	return paths, underscore
}

// underscoreToolAliases maps the flattened-underscore spellings of dotted
// canonical names (fs.glob -> fs_glob) back to their canonical name. A
// spelling is refused when a path the set already admits owns it - a
// literal-underscore canonical name such as project_tree, or a connection
// alias - or when two distinct dotted names share it; the guards mirror
// buildToolAliasTable's one-to-one contract.
func underscoreToolAliases(canonicals []string, admitted map[string]bool) map[string]string {
	spellings := make(map[string]string, len(canonicals))
	ambiguous := make(map[string]bool)
	for _, name := range canonicals {
		if !strings.Contains(name, ".") {
			continue
		}
		spelling := strings.ReplaceAll(name, ".", "_")
		if admitted[spelling] {
			continue
		}
		if other, taken := spellings[spelling]; taken {
			if other != name {
				ambiguous[spelling] = true
			}
			continue
		}
		spellings[spelling] = name
	}
	aliases := make(map[string]string, len(spellings))
	for spelling, name := range spellings {
		if !ambiguous[spelling] {
			aliases[spelling] = name
		}
	}
	return aliases
}

// doPathCanonical maps an admitted ws.do path to its canonical tool name.
// The flattened-underscore table and the connection alias table are disjoint
// by construction - underscoreToolAliases refuses spellings an admitted path
// owns - so the lookup order cannot change the result.
func doPathCanonical(aliases *toolAliasTable, underscore map[string]string, path string) string {
	if canonical, ok := underscore[path]; ok {
		return canonical
	}
	return canonicalCodeModeToolName(aliases.canonical(path))
}

// maskDoSecrets applies server-scoped secret masking (session keys,
// credentials, PEM private keys, and dotted JWTs) for model-facing ws/do text
// before payload elision and truncation. Both s.doPreview and wsdo's
// error/trace/spill hook call this single pipeline so server-scoped secret
// masks (such as live session tokens) automatically cover every surface.
func (s *Server) maskDoSecrets(text string, keys ...string) string {
	return wsredact.DoCredentials(wslive.ScrubSessionKeys(s.liveTokens.Mask(text), keys...))
}

func (s *Server) doPreview(text string, keys ...string) string {
	text = wsredact.ElideEncodedPayloads(s.maskDoSecrets(text, keys...))
	if len(text) > 512 {
		text = strings.ToValidUTF8(text[:509], "") + "..."
	}
	return text
}

func (s *Server) invokeDoTool(ctx context.Context, id json.RawMessage, meta map[string]any, callerKey string, seq uint64, canonical string, args map[string]any, req wsdo.CallRequest, state *doCallState, collectors ...*doImages) wsdo.CallResult {
	started := time.Now()
	callID := fmt.Sprintf("do-%d-%d", seq, req.Step)
	parentID, _ := meta[mcpframe.ToolCallIDMeta].(string)
	if strings.TrimSpace(parentID) != "" {
		parentID = wsaudit.NormalizeID(parentID)
	} else {
		parentID = ""
	}
	// Capture identity before stripping the transport-only write key.
	gateCallerKey, _ := args["session_key"].(string)
	if strings.TrimSpace(gateCallerKey) == "" {
		gateCallerKey = callerKey
	}
	// An inherited fs.write/fs.edit key only drives the split-base guard: the
	// handler, approval preview and audit see the arguments the script passed.
	var inheritedRefusal string
	if isFSWriteTool(canonical) && blankDoArgument(req.Args["session_key"]) {
		if key, _ := args["session_key"].(string); key != "" {
			entry, found := s.lookupSession(key)
			inheritedRefusal = s.splitBaseRefusalText(canonical, args, key, entry, found)
			args = maps.Clone(args)
			delete(args, "session_key")
		}
	}
	innerKey, _ := args["session_key"].(string)
	preview := canonical + ": HTTP request"
	// The pre-preview input length, known only when the preview is built
	// from the arguments themselves.
	origInBytes, hasOrigIn := 0, false
	if s.targetsHTTPAuthRequest(canonical, args) {
		preview = httpAuthRequestPreview
	} else if !isCurlTool(canonical) {
		input, _ := json.Marshal(args)
		origInBytes, hasOrigIn = len(input), true
		preview = s.doPreview(string(input), callerKey, innerKey)
	}
	audit := func(kind wsaudit.Kind, out string, ok bool, blocks []contentBlock) {
		// Curl emits metadata-only envelopes when its request settles.
		if s.auditSink == nil || canonical == curlTool {
			return
		}
		session, harness := s.conversation, s.currentHarness()
		if session == "" && callerKey != "" {
			session = wsmailbox.ReplyID(callerKey)
		}
		if session == "" {
			session = "do"
		}
		if harness == "" {
			harness = "mcp"
		}
		ev, _ := wsaudit.NewEnvelope(session, harness, time.Now(), kind)
		ev.ID = doInnerAuditID(seq, req.Step, kind)
		ev.Subkind, ev.CallID = canonical, callID
		// Only provider-supplied identity joins the outer harness audit row.
		// The synthetic do execution id is local and proves no such relation.
		ev.ParentID = parentID
		ev.Meta = map[string]any{"parent_tool": "do", "line": req.Line, "step": req.Step, "finally": req.Finally}
		if isFSWriteTool(canonical) && state != nil {
			ev.Meta["mutation_id"] = fmt.Sprintf("%s#%d", state.id, req.Step)
		}
		if kind == wsaudit.KindToolCall {
			ev.In = preview
			if hasOrigIn {
				ev.Meta[wsaudit.MetaOrigInBytes] = origInBytes
			}
		} else {
			ev.Meta[wsaudit.MetaOrigOutBytes] = len(out)
			setDoImageMeta(ev.Meta, blocks)
			// A job accessor can answer with a whole HTTP response.
			if !isCurlTool(canonical) {
				ev.Out = s.doPreview(out, callerKey, innerKey)
			}
			ev.Meta["ok"], ev.Meta["duration_ms"] = ok, time.Since(started).Milliseconds()
		}
		// Sink's contract is a prompt, memory-only append; store backpressure
		// drops an event rather than stalling this producer. Errors are advisory.
		_ = s.auditSink.Append(ctx, ev)
	}
	audit(wsaudit.KindToolCall, "", true, nil)
	s.debugEvent("do.inner_call", map[string]any{"tool": canonical, "line": req.Line, "step": req.Step, "finally": req.Finally, "call_id": callID})
	// Data-read handlers lift their direct-MCP caps to this ceiling and fail
	// closed beyond it; the value stays in the script heap unless returned.
	ctx = wsdo.WithCallBudget(ctx, wsdo.DefaultCallBudget())
	// strictArgSchema is set by callToolInternal only at its
	// strictDoArguments failure point; never inferred from refusal text.
	var strictArgSchema *wsdo.InputSchema
	var resp response
	if inheritedRefusal != "" {
		resp = splitBaseRefusalResponse(id, inheritedRefusal)
	} else {
		resp = s.callToolInternal(ctx, doRequest(id, canonical, args, meta), dispatchOptions{doInner: true, curlAuditSeq: seq, suppressPiggyback: true, inner: &req, doCall: state, callerKey: gateCallerKey, strictArgSchema: &strictArgSchema})
	}
	if state != nil {
		state.prepareRefused = state.prepareRefused || resp.prepareRefusal
		if !responseIsError(resp) && state.prepareWarning == "" {
			state.prepareWarning = resp.prepareWarning
		}
	}
	for _, images := range collectors {
		images.collect(resp)
	}
	text := doResponseText(resp)
	failed := responseIsError(resp)
	baseText := text
	if failed && resp.splitBaseRefusal == "" {
		text = doOuterSessionKeyGuidance(text, callerKey)
	}
	var blocks []contentBlock
	if resp.Error == nil {
		result, _ := resp.Result.(map[string]any)
		blocks = doContentBlocks(result["content"])
	}
	audit(wsaudit.KindToolResult, text, !failed, blocks)
	if ls := s.live.existing(callerKey); ls != nil {
		now := time.Now().UnixMilli()
		release, ownerErr := s.lockLiveRingOwner(callerKey, ls.dir, ls.slot)
		ls.mu.Lock()
		ls.state.RecordDoSubCall(callID, parentID, canonical, preview, started.UnixMilli(), now, failed)
		entries := ls.state.FlushTools()
		snap := ls.state.Snapshot(now)
		if len(entries) > 0 {
			ls.dirty = true
			ls.scheduleLocked(currentLiveSeams().debounce)
		}
		ls.ringMu.Lock()
		ls.mu.Unlock()
		s.appendSessionRingOwned(callerKey, ls, entries, ownerErr == nil)
		ls.ringMu.Unlock()
		if release != nil {
			release()
		}
		if ls.slot != nil {
			if ls.publish != nil {
				ls.publish(snap)
			} else {
				ls.slot.Publish(snap)
			}
		}
	}
	result := wsdo.CallResult{Value: text, Summary: s.doPreview(text, callerKey, innerKey)}
	if isCurlTool(canonical) {
		result.Summary = canonical + ": call completed"
		if failed {
			result.Summary = canonical + ": call failed"
		}
	}
	if resp.splitBaseRefusal != "" {
		// Typed split-base signal (6533): wsdo records it by JS error
		// identity and formats an uncaught escape verbatim. Never derive
		// it from text.
		result.SplitBaseRefusal = resp.splitBaseRefusal
	}
	if !failed {
		warning := doWarningSummary(resp, text)
		if canonical == "mailbox.send" && args["format"] == "text" {
			for _, line := range strings.Split(text, "\n") {
				if strings.HasPrefix(line, "failed ") {
					warning = strings.TrimSpace(warning + "\n" + line)
				}
			}
		}
		if canonical == "config.get" && args["keys"] != nil && args["format"] == "text" {
			if bulkWarning := doConfigBulkTextWarnings(text); bulkWarning != "" {
				warning = strings.TrimSpace(warning + "\n" + bulkWarning)
			}
		}
		if warning != "" {
			result.HasWarning = true
			result.Summary = s.doPreview(warning, callerKey, innerKey)
		}
	}
	if failed {
		if strictArgSchema != nil {
			// Problem is the existing schema-free text (with outer-key
			// guidance); Message is the exact catchable JS text: the same
			// composition over baseText plus the schema block. Trace and
			// audit above used the schema-free text.
			message := doOuterSessionKeyGuidance(baseText+"\n"+wsdo.InputSchemaMarker+"\n"+strictArgSchema.Text, callerKey)
			result.Err = &wsdo.ArgumentError{Problem: text, Message: message, Schema: strictArgSchema}
		} else {
			result.Err = fmt.Errorf("%s", text)
		}
	} else if format, _ := args["format"].(string); isCurlTool(canonical) || canonical == "fs.pipe" || canonical == httpAuthRequestSecretTool || canonical == agentDecideApprovalTool || strings.EqualFold(strings.TrimSpace(format), "json") {
		if err := json.Unmarshal([]byte(text), &result.Value); err != nil {
			result.Err = fmt.Errorf("%s returned invalid JSON: %w", canonical, err)
		}
	}
	return result
}

// doWarningSummary reads diagnostic fields at the result boundary, not arbitrary
// nested user data. Put warnings first so a long ordinary payload cannot hide
// them behind the trace preview limit.
func doWarningSummary(resp response, text string) string {
	var warnings []string
	var collect func(any)
	collect = func(value any) {
		raw, err := json.Marshal(value)
		if err != nil {
			return
		}
		var fields map[string]any
		if json.Unmarshal(raw, &fields) != nil {
			return
		}
		// config.get bulk rows carry their own resolution diagnostics.
		if fields["mode"] == "resolved-v1" {
			if rows, ok := fields["results"].([]any); ok {
				for _, row := range rows {
					collect(row)
				}
			}
		}
		// Tracker sync has a documented nested diagnostic envelope; do not
		// recursively scan arbitrary user values.
		if sync, ok := fields["sync"].(map[string]any); ok {
			collect(map[string]any{"wikiWarnings": sync["wikiWarnings"]})
		}
		for _, key := range []string{"warning", "warnings", "diagnostics", "failed", "wikiWarnings"} {
			value := fields[key]
			present := false
			switch v := value.(type) {
			case string:
				present = strings.TrimSpace(v) != ""
			case []any:
				present = len(v) > 0
			case map[string]any:
				present = len(v) > 0
			}
			if present {
				encoded, _ := json.Marshal(value)
				warnings = append(warnings, key+": "+string(encoded))
			}
		}
	}
	var decoded any
	if json.Unmarshal([]byte(text), &decoded) == nil {
		collect(decoded)
	} else {
		heading := ""
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if heading != "" && strings.HasPrefix(line, "- ") {
				// Implement routing prints an explicit empty-section sentinel.
				if !strings.EqualFold(line, "- none") {
					warnings = append(warnings, heading+" "+line)
				}
				continue
			}
			heading = ""
			lower := strings.ToLower(line)
			for _, prefix := range []string{"warning:", "warnings:", "diagnostic:", "diagnostics:", "summary warnings:"} {
				if strings.HasPrefix(lower, prefix) {
					if strings.TrimSpace(line[len(prefix):]) != "" {
						warnings = append(warnings, line)
					} else {
						heading = line
					}
					break
				}
			}
		}
	}
	if result, ok := resp.Result.(map[string]any); ok {
		if structured, ok := result["structuredContent"]; ok {
			collect(structured)
		}
	}
	return strings.Join(warnings, "\n")
}

// Bulk config.get flattens each row's warning onto its scope line. Restrict this
// recognition to that tool contract; arbitrary tool payloads can contain the
// same words as ordinary data.
func doConfigBulkTextWarnings(text string) string {
	var warnings []string
	for _, line := range strings.Split(text, "\n") {
		scope := strings.LastIndex(line, " [scope:")
		if scope < 0 {
			continue
		}
		_, suffix, ok := strings.Cut(line[scope:], "]")
		if !ok {
			continue
		}
		if warning, ok := strings.CutPrefix(strings.TrimSpace(suffix), "warning: "); ok && strings.TrimSpace(warning) != "" {
			warnings = append(warnings, "warning: "+warning)
		}
	}
	return strings.Join(warnings, "\n")
}
