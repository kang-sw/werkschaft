package wsdashboard

import (
	"math"
	"slices"

	"github.com/kang-sw/devenv/internal/wslive"
)

// sameSnapshotBeat proves identical JSON with UpdatedAt zeroed. InProcessLive
// is not serialized; holder fields are serialized and must participate here.
// This compares values, never caller-owned container identities, against the
// immutable decoded snapshot. It is deliberately stricter than JSON equality:
// even omitted empty containers must match nilness, so uncertain cases fall
// back to encoding. Ignored BatchView fields do not participate.
func sameSnapshotBeat(a, b wslive.Snapshot) bool {
	return a.SchemaVersion == b.SchemaVersion && a.ReplyID == b.ReplyID &&
		a.Adapter == b.Adapter && a.HeartbeatMs == b.HeartbeatMs &&
		a.HolderID == b.HolderID && sameBeatPointerValue(a.HolderSeq, b.HolderSeq) &&
		a.WorkflowModeApplied == b.WorkflowModeApplied && a.WorkflowModeEffective == b.WorkflowModeEffective &&
		a.WorkflowModeStale == b.WorkflowModeStale && a.WorkflowModeFallback == b.WorkflowModeFallback &&
		sameBeatLead(a.Lead, b.Lead) && sameBeatSlice(a.Agents, b.Agents, sameBeatAgent) &&
		sameBeatObservedAgents(a.ObservedAgents, b.ObservedAgents) &&
		sameBeatPointer(a.Usage, b.Usage, sameBeatUsage) && sameBeatPointerValue(a.Repo, b.Repo) &&
		sameBeatPointer(a.Host, b.Host, sameBeatHost) && sameBeatValues(a.Commands, b.Commands)
}

// Float equality must retain signed zero: encoding/json emits -0 and 0 as
// distinct bytes for non-omitted floats. Rejecting NaN also keeps failures on
// the marshal path, even if a test-provided parse were to return one.
func sameBeatFloat(a, b float64) bool {
	return !math.IsNaN(a) && !math.IsInf(a, 0) && math.Float64bits(a) == math.Float64bits(b)
}

func sameBeatPointerValue[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameBeatPointer[T any](a, b *T, equal func(T, T) bool) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return equal(*a, *b)
}

// Nilness matters for non-omitempty slices (ToolNames, History, Requests,
// Parts); retaining it for every slice is a conservative proof as well.
func sameBeatValues[T comparable](a, b []T) bool {
	return (a == nil) == (b == nil) && slices.Equal(a, b)
}

func sameBeatSlice[T any](a, b []T, equal func(T, T) bool) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func sameBeatActivity(a, b wslive.Activity) bool {
	return a.Phase == b.Phase && a.PhaseStartedAt == b.PhaseStartedAt &&
		a.Done == b.Done && a.Failed == b.Failed && a.Caption == b.Caption &&
		sameBeatSlice(a.Batches, b.Batches, sameBeatBatchView) && sameBeatPointerValue(a.Permission, b.Permission)
}

func sameBeatBatchView(a, b wslive.BatchView) bool {
	return a.Epoch == b.Epoch && a.Seq == b.Seq && sameBeatValues(a.ToolNames, b.ToolNames) &&
		a.CallCount == b.CallCount && a.Failed == b.Failed && a.StartedAt == b.StartedAt && a.EndedAt == b.EndedAt &&
		sameBeatPointerValue(a.Running, b.Running) && sameBeatPointerValue(a.Generating, b.Generating)
}

func sameBeatLead(a, b wslive.Lead) bool {
	return sameBeatActivity(a.Activity, b.Activity) && a.LiveAt == b.LiveAt &&
		sameBeatPointer(a.ReasoningSummary, b.ReasoningSummary, sameBeatReasoningSummary) &&
		sameBeatPointer(a.Observed, b.Observed, sameBeatObservedModel) &&
		sameBeatPointer(a.LastTurnOutput, b.LastTurnOutput, sameBeatModelObservation) &&
		sameBeatPointer(a.OutputRate, b.OutputRate, sameBeatOutputRate) &&
		a.TurnStartedAt == b.TurnStartedAt && a.TurnOrigin == b.TurnOrigin && a.TurnAddedTokens == b.TurnAddedTokens &&
		a.PreviousTurnMs == b.PreviousTurnMs && sameBeatPointerValue(a.Reply, b.Reply) &&
		sameBeatPointer(a.ToolGap, b.ToolGap, sameBeatToolSummary)
}

func sameBeatAgent(a, b wslive.Agent) bool {
	return sameBeatActivity(a.Activity, b.Activity) && sameBeatPointer(a.Observed, b.Observed, sameBeatObservedModel) &&
		a.ID == b.ID && a.ParentID == b.ParentID && a.Label == b.Label && a.ReplyID == b.ReplyID &&
		a.AgentKind == b.AgentKind && a.Harness == b.Harness && a.TierBundle == b.TierBundle &&
		a.TierBundleTier == b.TierBundleTier && a.Status == b.Status && a.StartedAt == b.StartedAt &&
		a.EndedAt == b.EndedAt && a.EndUnknown == b.EndUnknown && a.ActivityStartedAt == b.ActivityStartedAt &&
		a.ActiveMs == b.ActiveMs && a.TurnStartedAt == b.TurnStartedAt && a.LastTurnStartedAt == b.LastTurnStartedAt &&
		a.Model == b.Model && a.Effort == b.Effort && a.ContextTokens == b.ContextTokens &&
		sameBeatFloat(a.OutputTps, b.OutputTps) && a.ContextWindow == b.ContextWindow &&
		sameBeatPointer(a.ContextCompaction, b.ContextCompaction, sameBeatUsageCompaction) &&
		a.Compacting == b.Compacting && a.Compactions == b.Compactions && a.CompactionWarnings == b.CompactionWarnings &&
		a.CompactOrigin == b.CompactOrigin && a.BackgroundTasks == b.BackgroundTasks &&
		a.Holding == b.Holding && a.Alive == b.Alive && a.HoldingShell == b.HoldingShell &&
		a.Playbook == b.Playbook && a.Role == b.Role && a.Authority == b.Authority
}

func sameBeatModelObservation(a, b wslive.ModelObservation) bool {
	return a.ID == b.ID && a.Model == b.Model && a.Source == b.Source && a.At == b.At &&
		a.Effort == b.Effort && a.EffortSource == b.EffortSource && sameBeatPointer(a.OutputTps, b.OutputTps, sameBeatFloat)
}

func sameBeatObservedModel(a, b wslive.ObservedModel) bool {
	return sameBeatModelObservation(a.Current, b.Current) && sameBeatValues(a.History, b.History)
}

func sameBeatObservedAgents(a, b map[string]*wslive.ObservedModel) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for key, value := range a {
		other, ok := b[key]
		if !ok || !sameBeatPointer(value, other, sameBeatObservedModel) {
			return false
		}
	}
	return true
}

func sameBeatOutputRate(a, b wslive.OutputRate) bool {
	return a.At == b.At && sameBeatFloat(a.OutputTps, b.OutputTps)
}

func sameBeatUsage(a, b wslive.Usage) bool {
	return sameBeatPointerValue(a.Background, b.Background) && sameBeatPointerValue(a.Monitors, b.Monitors) &&
		sameBeatPointer(a.Context, b.Context, sameBeatUsageContext) && sameBeatSlice(a.Limits, b.Limits, sameBeatUsageLimit) &&
		a.LimitsAsOf == b.LimitsAsOf && sameBeatPointer(a.Cost, b.Cost, sameBeatUsageCost)
}

func sameBeatUsageCompaction(a, b wslive.UsageCompaction) bool {
	return a.Soft == b.Soft && a.Hard == b.Hard && sameBeatValues(a.Milestones, b.Milestones) &&
		a.AdvisoryEnabled == b.AdvisoryEnabled
}

func sameBeatUsageContext(a, b wslive.UsageContext) bool {
	return sameBeatPointerValue(a.Tokens, b.Tokens) && a.Window == b.Window &&
		sameBeatPointer(a.Percent, b.Percent, sameBeatFloat) && sameBeatPointer(a.CacheHit, b.CacheHit, sameBeatFloat) &&
		sameBeatPointer(a.Compaction, b.Compaction, sameBeatUsageCompaction) && sameBeatPointerValue(a.Breakdown, b.Breakdown)
}

func sameBeatUsageLimit(a, b wslive.UsageLimit) bool {
	return a.Kind == b.Kind && sameBeatFloat(a.Percent, b.Percent) && a.ResetsAt == b.ResetsAt
}

func sameBeatUsageCost(a, b wslive.UsageCost) bool {
	return sameBeatFloat(a.USD, b.USD) && a.Estimate == b.Estimate && a.Incomplete == b.Incomplete
}

func sameBeatHost(a, b wslive.Host) bool {
	return a.BackgroundTasks == b.BackgroundTasks && sameBeatPointerValue(a.Background, b.Background) &&
		sameBeatPointerValue(a.Monitors, b.Monitors) && a.BgExecCount == b.BgExecCount &&
		a.BgExecSelf == b.BgExecSelf && a.BgExecDesc == b.BgExecDesc && sameBeatPointerValue(a.Failure, b.Failure) &&
		sameBeatValues(a.MCPBroken, b.MCPBroken) && sameBeatPointerValue(a.Retry, b.Retry) &&
		sameBeatPointerValue(a.QuotaContinuation, b.QuotaContinuation) && a.ReportedModel == b.ReportedModel
}

func sameBeatReasoningSummary(a, b wslive.ReasoningSummary) bool {
	return a.V == b.V && a.Producer == b.Producer && a.Turn == b.Turn && a.Revision == b.Revision &&
		sameBeatPointerValue(a.ActiveRequest, b.ActiveRequest) && a.Truncated == b.Truncated &&
		sameBeatSlice(a.Requests, b.Requests, sameBeatSummaryAttempt)
}

func sameBeatSummaryAttempt(a, b wslive.SummaryAttempt) bool {
	return a.Request == b.Request && a.Attempt == b.Attempt && a.Provider == b.Provider && a.API == b.API &&
		a.Model == b.Model && a.Status == b.Status && a.Truncated == b.Truncated && sameBeatValues(a.Parts, b.Parts)
}

func sameBeatToolSummary(a, b wslive.ToolSummary) bool {
	return a.Calls == b.Calls && a.Failed == b.Failed && a.DurationMs == b.DurationMs &&
		sameBeatValues(a.Tools, b.Tools) && a.OtherCalls == b.OtherCalls &&
		sameBeatSlice(a.Batches, b.Batches, sameBeatToolBatch) && a.BatchesOmitted == b.BatchesOmitted &&
		sameBeatPointerValue(a.Usage, b.Usage) && a.InBytes == b.InBytes && a.OutBytes == b.OutBytes
}

func sameBeatToolBatch(a, b wslive.ToolBatch) bool {
	return sameBeatValues(a.Names, b.Names) && sameBeatValues(a.Tools, b.Tools) &&
		a.Calls == b.Calls && a.Failed == b.Failed && a.DurationMs == b.DurationMs &&
		sameBeatPointerValue(a.Usage, b.Usage) && a.InBytes == b.InBytes && a.OutBytes == b.OutBytes &&
		sameBeatValues(a.CallArgs, b.CallArgs)
}
