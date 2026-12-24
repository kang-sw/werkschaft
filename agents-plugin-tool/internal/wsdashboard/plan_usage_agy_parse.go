package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslive"
)

type agyProbeOutcome int

const (
	agyOutcomeUnavailable agyProbeOutcome = iota
	agyOutcomeOK
	agyOutcomeAuthHold
	agyOutcomeBilledLatch
)

type agyUsageEnvelope struct {
	Status         string           `json:"status"`
	NumTurns       int              `json:"num_turns"`
	ConversationID string           `json:"conversation_id"`
	Command        *agyUsageCommand `json:"command"`
}

type agyUsageCommand struct {
	Name string        `json:"name"`
	Data *agyUsageData `json:"data"`
}

type agyUsageData struct {
	Groups []json.RawMessage `json:"groups"`
}

type agyUsageGroup struct {
	Name    string            `json:"name"`
	Buckets []json.RawMessage `json:"buckets"`
}

func agyUsageAuthRequired(stderr []byte) bool {
	text := strings.ToLower(string(stderr))
	return strings.Contains(text, strings.ToLower(agyAuthRequiredMarker)) ||
		strings.Contains(text, "please sign in to view account usage")
}

func parseAgyUsageOutput(stdout, stderr []byte, stdoutOverflow, stderrOverflow bool, cmdErr error, at int64) (agyProbeOutcome, []planUsageEntry) {
	outcome, groups, _ := parseAgyUsageOutputWithHealth(stdout, stderr, stdoutOverflow, stderrOverflow, cmdErr, at)
	return outcome, groups
}

// parseAgyUsageOutputWithHealth additionally reports, per model group,
// whether the raw result proves health under the strict admission rules:
// exactly the five-hour and seven-day windows, each present once, parsed
// from an in-range remaining fraction (display clamping of out-of-range
// values does not qualify), non-disabled, valid and below 100%, with a
// future reset. Any malformed, duplicate, disabled or exhausted bucket in
// the group disqualifies it. Display groups stay permissive as before.
func parseAgyUsageOutputWithHealth(stdout, stderr []byte, stdoutOverflow, stderrOverflow bool, cmdErr error, at int64) (agyProbeOutcome, []planUsageEntry, map[string]bool) {
	if agyUsageAuthRequired(stderr) {
		return agyOutcomeAuthHold, nil, nil
	}
	if stdoutOverflow {
		// Truncated stdout cannot prove the turn was unbilled; latch conservatively.
		return agyOutcomeBilledLatch, nil, nil
	}
	var env agyUsageEnvelope
	parsed := len(bytes.TrimSpace(stdout)) > 0 && json.Unmarshal(stdout, &env) == nil
	if parsed && (env.NumTurns > 0 || strings.TrimSpace(env.ConversationID) != "") {
		return agyOutcomeBilledLatch, nil, nil
	}
	if stderrOverflow || cmdErr != nil || !parsed {
		return agyOutcomeUnavailable, nil, nil
	}
	if env.Status != "" && env.Status != "SUCCESS" {
		return agyOutcomeUnavailable, nil, nil
	}
	if env.Command == nil || env.Command.Name != "usage" || env.Command.Data == nil || len(env.Command.Data.Groups) == 0 {
		return agyOutcomeUnavailable, nil, nil
	}
	groups := make([]planUsageEntry, 0, len(env.Command.Data.Groups))
	seenGroup := map[string]bool{}
	healthGroupCount := map[string]int{}
	healthyGroups := map[string]bool{}
	for _, rawGroup := range env.Command.Data.Groups {
		var g agyUsageGroup
		if json.Unmarshal(rawGroup, &g) != nil {
			continue
		}
		spec, ok := agyKnownGroups[strings.ToLower(strings.TrimSpace(g.Name))]
		if !ok {
			continue
		}
		healthGroupCount[spec.key]++
		duplicateGroup := healthGroupCount[spec.key] > 1
		if seenGroup[spec.key] {
			// A repeated group makes coverage ambiguous: it cannot prove health.
			healthyGroups[spec.key] = false
			continue
		}
		windows := make([]planUsageWindow, 0, len(g.Buckets))
		groupHealthy := true
		kinds := map[string]int{}
		for _, rawBucket := range g.Buckets {
			w, displayOK, rawValid := parseAgyBucketRaw(rawBucket, at)
			if !displayOK {
				groupHealthy = false
				continue
			}
			windows = append(windows, w)
			kinds[w.Kind]++
			if !rawValid || w.Disabled || !validUsage(w.Percent) || w.Percent >= 100 || w.ResetsAt <= at {
				groupHealthy = false
			}
		}
		if len(windows) == 0 {
			continue
		}
		if duplicateGroup {
			// Count known groups independently from display acceptance: an empty
			// or malformed first group must still disqualify a clean duplicate.
			groupHealthy = false
		}
		if kinds["five_hour"] != 1 || kinds["seven_day"] != 1 {
			groupHealthy = false
		}
		healthyGroups[spec.key] = groupHealthy
		seenGroup[spec.key] = true
		sortAgyWindows(windows)
		groups = append(groups, planUsageEntry{
			Harness: "agy",
			Group:   spec.key,
			Label:   spec.label,
			Source:  agyUsageSource,
			AsOf:    at,
			Windows: windows,
		})
	}
	if len(groups) == 0 {
		return agyOutcomeUnavailable, nil, nil
	}
	sortAgyGroups(groups)
	return agyOutcomeOK, groups, healthyGroups
}

func parseAgyBucket(raw json.RawMessage, at int64) (planUsageWindow, bool) {
	w, ok, _ := parseAgyBucketRaw(raw, at)
	return w, ok
}

// parseAgyBucketRaw additionally reports whether the raw remaining fraction
// was in range. Display parsing clamps out-of-range fractions into
// [0,100] percent (permissive); health proof must not: a clamped reading
// is not a valid raw value.
func parseAgyBucketRaw(raw json.RawMessage, at int64) (planUsageWindow, bool, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return planUsageWindow{}, false, false
	}
	var window string
	if json.Unmarshal(fields["window"], &window) != nil {
		return planUsageWindow{}, false, false
	}
	var kind string
	switch window {
	case "5h":
		kind = "five_hour"
	case "weekly":
		kind = "seven_day"
	default:
		return planUsageWindow{}, false, false
	}
	rawFrac, ok := fields["remaining_fraction"]
	if !ok || string(bytes.TrimSpace(rawFrac)) == "null" {
		return planUsageWindow{}, false, false
	}
	var frac float64
	if json.Unmarshal(rawFrac, &frac) != nil || math.IsNaN(frac) || math.IsInf(frac, 0) {
		return planUsageWindow{}, false, false
	}
	pct := (1 - frac) * 100
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	pct = math.Round(pct*1e6) / 1e6
	resetsAt, ok := parseAgyResetTime(fields["reset_time"])
	if !ok {
		return planUsageWindow{}, false, false
	}
	var disabled bool
	if rawDisabled, has := fields["disabled"]; has && string(bytes.TrimSpace(rawDisabled)) != "null" {
		if json.Unmarshal(rawDisabled, &disabled) != nil {
			return planUsageWindow{}, false, false
		}
	}
	rawValid := frac >= 0 && frac <= 1
	return planUsageWindow{
		Kind:     kind,
		Percent:  pct,
		ResetsAt: resetsAt,
		AsOf:     at,
		Disabled: disabled,
	}, true, rawValid
}

func parseAgyResetTime(raw json.RawMessage) (int64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return 0, false
	}
	if trimmed[0] == '"' {
		var text string
		if json.Unmarshal(trimmed, &text) != nil || text == "" {
			return 0, false
		}
		t, err := time.Parse(time.RFC3339Nano, text)
		if err != nil || t.UnixMilli() <= 0 {
			return 0, false
		}
		return t.UnixMilli(), true
	}
	var num float64
	if json.Unmarshal(trimmed, &num) == nil && num > 0 && !math.IsNaN(num) && !math.IsInf(num, 0) {
		if num < 1e12 {
			num *= 1000
		}
		if num > maxJavaScriptDateMillis || num > math.MaxInt64 {
			return 0, false
		}
		return int64(num), true
	}
	return 0, false
}

func sortAgyGroups(groups []planUsageEntry) {
	sort.SliceStable(groups, func(i, j int) bool {
		return agyGroupByKey[groups[i].Group].order < agyGroupByKey[groups[j].Group].order
	})
}

func sortAgyWindows(windows []planUsageWindow) {
	order := func(kind string) int {
		if kind == "five_hour" {
			return 0
		}
		return 1
	}
	sort.SliceStable(windows, func(i, j int) bool {
		return order(windows[i].Kind) < order(windows[j].Kind)
	})
}

// cappedBuffer enforces a per-stream byte cap, cancelling the subprocess as
// soon as that stream exceeds its budget while retaining bytes read up to the
// cap for auth-marker and latch inspection.
type cappedBuffer struct {
	mu         sync.Mutex
	remaining  int
	overflowed bool
	onOverflow func()
	buf        bytes.Buffer
}

func (w *cappedBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	if w.overflowed {
		w.mu.Unlock()
		return len(p), nil
	}
	if len(p) > w.remaining {
		if w.remaining > 0 {
			_, _ = w.buf.Write(p[:w.remaining])
			w.remaining = 0
		}
		w.overflowed = true
		cb := w.onOverflow
		w.mu.Unlock()
		if cb != nil {
			cb()
		}
		return len(p), nil
	}
	_, _ = w.buf.Write(p)
	w.remaining -= len(p)
	w.mu.Unlock()
	return len(p), nil
}

func (w *cappedBuffer) snapshot() ([]byte, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.buf.Bytes()), w.overflowed
}

func agyCommandEnv(base []string) []string {
	if base == nil {
		base = os.Environ()
	}
	const key = "AGY_CLI_DISABLE_AUTO_UPDATE"
	const harnessKey = "WS_MCP_HARNESS"
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		name, _, ok := strings.Cut(entry, "=")
		if ok && (name == key || name == harnessKey ||
			runtime.GOOS == "windows" && (strings.EqualFold(name, key) || strings.EqualFold(name, harnessKey))) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, key+"=true")
}

func runAgyUsageCommand(parentCtx context.Context, prog string, pre, baseEnv []string, timeout time.Duration) (stdout, stderr []byte, stdoutOverflow, stderrOverflow bool, err error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()
	run := func(tail ...string) ([]byte, []byte, bool, bool, error) {
		args := append(slices.Clone(pre), tail...)
		cmd := exec.CommandContext(ctx, prog, args...)
		cmd.Stdin = nil
		// Keep browser suppression local to background probes, including old CLIs.
		cmd.Env = applyEnvContract(agyCommandEnv(baseEnv), map[string]string{
			"SSH_CONNECTION": "1", "SSH_TTY": "1",
		}, nil, envFoldDefault())
		configureAgyUsageCmd(cmd)
		cmd.Cancel = func() error {
			if cmd.Process != nil {
				return execjob.KillTree(cmd.Process.Pid)
			}
			return nil
		}
		cmd.WaitDelay = 2 * time.Second
		outBuf := &cappedBuffer{remaining: agyMaxOutputBytes, onOverflow: cancel}
		errBuf := &cappedBuffer{remaining: agyMaxOutputBytes, onOverflow: cancel}
		cmd.Stdout, cmd.Stderr = outBuf, errBuf
		err := cmd.Run()
		stdout, stdoutOverflow := outBuf.snapshot()
		stderr, stderrOverflow := errBuf.snapshot()
		return stdout, stderr, stdoutOverflow, stderrOverflow, err
	}
	stdout, stderr, stdoutOverflow, stderrOverflow, err = run("usage", "--json")
	text := strings.ToLower(string(stderr))
	// Retry only unsupported CLI syntax, never an auth failure or partial output.
	if err != nil && ctx.Err() == nil && !stdoutOverflow && !stderrOverflow &&
		len(bytes.TrimSpace(stdout)) == 0 && !agyUsageAuthRequired(stderr) &&
		!strings.Contains(text, "auth") && !strings.Contains(text, "sign in") &&
		!strings.Contains(text, "sign-in") && !strings.Contains(text, "login") &&
		(strings.Contains(text, "unknown command") || strings.Contains(text, "unknown flag") ||
			strings.Contains(text, "unrecognized command") || strings.Contains(text, "unrecognized flag") ||
			strings.Contains(text, "unrecognized option")) {
		return run("-p", "/usage", "--output-format", "json", "--print-timeout", agyPrintTimeoutArg)
	}
	return stdout, stderr, stdoutOverflow, stderrOverflow, err
}

// agyHistory returns the full pruned agy usage history.
func (s *planUsageStore) agyHistory(now int64) planUsageHistoryProjection {
	if s == nil {
		return planUsageHistoryProjection{SchemaVersion: 1, Status: "empty", Samples: []planUsageSample{}}
	}
	return s.historyFile(&s.agyHist, agyHistorySpec, now)
}

// entriesWithoutAgy is the entries the shared history projection covers: agy
// keeps its own grouped history (agyHistoryView).
func entriesWithoutAgy(entries []planUsageEntry) []planUsageEntry {
	var filtered []planUsageEntry
	for _, e := range entries {
		if e.Harness != "agy" {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

// addAgyHistory sets the ?history=1 response's agy member when an agy entry
// exists.
func (s *planUsageStore) addAgyHistory(body map[string]any, entries []planUsageEntry, now int64) {
	if agy, ok := s.agyHistoryMember(entries, now); ok {
		body["agyHistory"] = agy
	}
}

// agyHistoryMember is the ?history=1 member for agy entries and reports
// whether one exists; a response without an agy entry carries no member.
func (s *planUsageStore) agyHistoryMember(entries []planUsageEntry, now int64) (json.RawMessage, bool) {
	for _, e := range entries {
		if e.Harness == "agy" {
			return s.agyHistoryView(entries, now), true
		}
	}
	return nil, false
}

// agyHistoryView returns the projected ?history=1 member for agy entries.
func (s *planUsageStore) agyHistoryView(entries []planUsageEntry, now int64) json.RawMessage {
	if s == nil {
		raw, _ := json.Marshal(planUsageHistoryProjection{SchemaVersion: 1, Status: "empty", Samples: []planUsageSample{}})
		return raw
	}
	var filtered []planUsageEntry
	for _, e := range entries {
		if e.Harness == "agy" {
			filtered = append(filtered, e)
		}
	}
	return s.historyFileView(&s.agyHist, agyHistorySpec, filtered, now)
}

// agyQuotaAdmissionForSlotLocked is the strict admission snapshot for the
// active or a named agy slot's model group. It shares the cached groups
// with the post-429 reset lookup but never the >=90% backfill: only a live
// >=100% or disabled window exhausts. HealthyProbeAt comes solely from
// generation-valid live-probe evidence for the same slot and group.
func (s *planUsageStore) agyQuotaAdmissionForSlotLocked(backend, slotID, model string, now int64) (wslive.QuotaAdmission, bool) {
	if backend != "agy" {
		return wslive.QuotaAdmission{}, false
	}
	active := s.agySlotKeyLocked()
	slot := slotID
	if slot == "" {
		slot = active
	}
	var groups []planUsageEntry
	if slot == active {
		groups = s.agyGroups
	} else {
		groups = s.agySlotGroups[slot]
	}
	group := agyModelGroupKey(model)
	for _, g := range groups {
		if g.Group != group {
			continue
		}
		adm := strictAdmissionDiagnostics(g.Windows, now)
		if ev, ok := s.agyHealthyProbes[agyHealthyProbeKey{slotID: slot, group: group}]; ok && ev.gen == s.agyGen {
			adm.HealthyProbeAt = ev.at
		}
		return adm, true
	}
	return wslive.QuotaAdmission{}, true
}

func (s *planUsageStore) agyQuotaResetAtForSlotLocked(backend, slotID, model string, now int64) (int64, bool) {
	if backend != "agy" {
		return 0, false
	}
	active := s.agySlotKeyLocked()
	var groups []planUsageEntry
	if slotID == "" || slotID == active {
		groups = s.agyGroups
	} else {
		groups = s.agySlotGroups[slotID]
	}
	group := agyModelGroupKey(model)
	for _, g := range groups {
		if g.Group != group {
			continue
		}
		if at := maxPlanReset(g.Windows, now, 100); at > 0 {
			return at, true
		}
		// plan-usage-agy.json is debounced (10m) and may lag live exhaustion;
		// accept a near-saturated bucket (>= 90%) from the active model group.
		return maxPlanReset(g.Windows, now, 90), true
	}
	return 0, true
}

func agyModelGroupKey(model string) string {
	lower := strings.ToLower(strings.TrimSpace(model))
	if strings.Contains(lower, "claude") || strings.Contains(lower, "gpt") ||
		strings.HasPrefix(lower, "o1") || strings.HasPrefix(lower, "o3") || strings.HasPrefix(lower, "o4") {
		return "claude_gpt"
	}
	return "gemini"
}

// agySlotPreviewsLocked projects cached inactive accounts without consulting
// the slot registry: registry access under mu would invert the slot lock order.
func (s *planUsageStore) agySlotPreviewsLocked(now int64) map[string]planUsageSlotPreview {
	active := s.agySlotKeyLocked()
	if active == "" {
		active = "default"
	}
	var pruned []planUsageHistoryRecord
	if s.agyHist.ok && s.agyHist.err == nil {
		pruned = prunePlanUsageHistory(s.agyHist.file.Records, now)
	}
	var out map[string]planUsageSlotPreview
	for slotID, groups := range s.agySlotGroups {
		if slotID == "" {
			slotID = "default"
		}
		if slotID == active {
			continue
		}
		preview := planUsageSlotPreview{}
		for _, g := range groups {
			if _, known := agyGroupByKey[g.Group]; !known {
				continue
			}
			cur := currentUsage(g, now)
			if len(cur.Windows) == 0 {
				continue
			}
			if preview.Groups == nil {
				preview.Groups = map[string]planUsageSlotPreview{}
			}
			preview.Groups[cur.Group] = planUsageSlotPreview{
				AsOf:    cur.AsOf,
				Windows: cur.Windows,
				Samples: projectPlanUsageHistoryForSlots(pruned, []planUsageEntry{cur}, map[string]string{"agy": slotID}, false),
			}
			if cur.AsOf > preview.AsOf {
				preview.AsOf = cur.AsOf
			}
		}
		if len(preview.Groups) > 0 {
			if out == nil {
				out = map[string]planUsageSlotPreview{}
			}
			out[slotID] = preview
		}
	}
	return out
}
