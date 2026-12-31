package wsdashboard

import (
	"encoding"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
)

func TestSnapshotHeartbeatFieldCoverage(t *testing.T) {
	// Each listed field is exercised below, including embedded fields and the
	// element shapes behind pointers, maps and slices. New fields require an
	// explicit inventory update and must survive the legacy oracle mutations.
	fields := map[string]string{
		"Snapshot":          "SchemaVersion ReplyID Adapter UpdatedAt HeartbeatMs Lead Agents ObservedAgents Usage Repo Host Commands HolderID HolderSeq WorkflowModeApplied WorkflowModeEffective WorkflowModeStale WorkflowModeFallback",
		"Activity":          "Phase PhaseStartedAt Done Failed Caption Batches Permission",
		"Lead":              "Activity LiveAt ReasoningSummary Observed LastTurnOutput OutputRate TurnStartedAt TurnOrigin TurnAddedTokens PreviousTurnMs Reply ToolGap",
		"Agent":             "Activity Observed ID ParentID Label ReplyID AgentKind Harness TierBundle TierBundleTier Status StartedAt EndedAt EndUnknown ActivityStartedAt ActiveMs TurnStartedAt LastTurnStartedAt Model Effort ContextTokens OutputTps ContextWindow ContextCompaction Compacting Compactions CompactionWarnings CompactOrigin BackgroundTasks Holding Alive HoldingShell Playbook Role Authority",
		"BatchView":         "Epoch Seq ToolNames CallCount Failed StartedAt EndedAt Running Generating",
		"RunningView":       "ToolName ArgsPreview StartedAt Done OthersRunning",
		"GeneratingView":    "Kind PhaseStartedAt ToolName Chars Tokens",
		"Permission":        "ToolName ArgsPreview StartedAt",
		"Reply":             "Text StartedAt Truncated",
		"ObservedModel":     "Current History",
		"ModelObservation":  "ID Model Source At Effort EffortSource OutputTps",
		"ModelChange":       "Model Previous At Source",
		"OutputRate":        "OutputTps At",
		"Usage":             "Background Monitors Context Limits LimitsAsOf Cost",
		"UsageContext":      "Tokens Window Percent CacheHit Compaction Breakdown",
		"UsageCompaction":   "Soft Hard Milestones AdvisoryEnabled",
		"ContextBreakdown":  "WSPrompt Compaction HasData WS File Exec Agent Mailbox Other Base",
		"UsageLimit":        "Kind Percent ResetsAt",
		"UsageCost":         "USD Estimate Incomplete",
		"Repo":              "Folder Branch Detached Upstream Ahead Behind Modified Staged Untracked Conflicted OpState AddedLines DeletedLines",
		"Host":              "BackgroundTasks Background Monitors BgExecCount BgExecSelf BgExecDesc Failure MCPBroken Retry QuotaContinuation ReportedModel",
		"Notice":            "Kind Text ResetsAt",
		"Retry":             "Attempt MaxRetries Error Status",
		"QuotaContinuation": "Status ResumeAt Attempts MaxAttempts Manual NoticeText",
		"SlashCommand":      "Name Description Source Layer",
		"ReasoningSummary":  "V Producer Turn Revision ActiveRequest Truncated Requests",
		"SummaryPair":       "Request Attempt",
		"SummaryAttempt":    "Request Attempt Provider API Model Status Truncated Parts",
		"SummaryPart":       "Output Part Text ObservedBytes RetainedBytes Truncated Status",
		"ToolSummary":       "Calls Failed DurationMs Tools OtherCalls Batches BatchesOmitted Usage InBytes OutBytes",
		"ToolBatch":         "Names Tools Calls Failed DurationMs Usage InBytes OutBytes CallArgs",
		"ToolTally":         "Name Calls",
		"TokenUsage":        "Input Output CacheRead CacheWrite",
		"ToolCallArgs":      "ParentID Name ArgsPreview ID Failed InBytes OutBytes",
	}
	seen := map[string]bool{}
	var paths [][]string
	var walk func(reflect.Type, []string)
	walk = func(typ reflect.Type, path []string) {
		// No custom serialization boundary is currently present. A future
		// marshaler needs its own oracle cases before reflection may traverse it.
		for _, iface := range []reflect.Type{
			reflect.TypeOf((*json.Marshaler)(nil)).Elem(),
			reflect.TypeOf((*json.Unmarshaler)(nil)).Elem(),
			reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem(),
			reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem(),
		} {
			if typ.Implements(iface) || reflect.PointerTo(typ).Implements(iface) {
				t.Fatalf("unaccounted serialization boundary: %v implements %v", typ, iface)
			}
		}
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice:
			walk(typ.Elem(), path)
		case reflect.Map:
			if typ.Key().Kind() != reflect.String {
				t.Fatalf("unaccounted map key shape: %v", typ)
			}
			walk(typ.Key(), nil)
			walk(typ.Elem(), path)
		case reflect.Struct:
			var actual []string
			for i := range typ.NumField() {
				field := typ.Field(i)
				if field.Anonymous && !field.IsExported() && field.Tag.Get("json") != "-" {
					t.Fatalf("unaccounted unexported embedding: %v.%s may promote JSON fields", typ, field.Name)
				}
				if field.IsExported() && field.Tag.Get("json") != "-" {
					actual = append(actual, field.Name)
				}
			}
			want, ok := fields[typ.Name()]
			if !ok || strings.Join(actual, " ") != want {
				t.Fatalf("unaccounted JSON fields in %v: got %q, accounted %q", typ, strings.Join(actual, " "), want)
			}
			seen[typ.Name()] = true
			for _, name := range actual {
				field, _ := typ.FieldByName(name)
				next := append(append([]string(nil), path...), name)
				paths = append(paths, next)
				walk(field.Type, next)
			}
		case reflect.String, reflect.Bool, reflect.Int, reflect.Int64, reflect.Uint64, reflect.Float64:
		default:
			t.Fatalf("unaccounted JSON shape: %v", typ)
		}
	}
	walk(reflect.TypeOf(wslive.Snapshot{}), nil)
	for name := range fields {
		if !seen[name] {
			t.Fatalf("stale field inventory: %s was not reached", name)
		}
	}
	for _, path := range paths {
		t.Run(strings.Join(path, "/"), func(t *testing.T) {
			var snap wslive.Snapshot
			snapshotHeartbeatSeed(t, reflect.ValueOf(&snap).Elem())
			snapshotHeartbeatMutation(t, snap, func(s *wslive.Snapshot) {
				v := snapshotHeartbeatField(reflect.ValueOf(s).Elem(), path)
				v.SetZero()
			})
		})
	}
	t.Logf("exercised %d field paths across %d JSON struct shapes", len(paths), len(seen))
}

// snapshotHeartbeatSeed populates every serialized branch so removing a field
// or changing a nested value is observable. It deliberately leaves json:"-"
// members alone; their separate tests assert the in-memory/ignored contracts.
func snapshotHeartbeatSeed(t testing.TB, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if f.IsExported() && f.Tag.Get("json") != "-" {
				snapshotHeartbeatSeed(t, v.Field(i))
			}
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		snapshotHeartbeatSeed(t, v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		snapshotHeartbeatSeed(t, v.Index(0))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		value := reflect.New(v.Type().Elem()).Elem()
		snapshotHeartbeatSeed(t, value)
		v.SetMapIndex(reflect.ValueOf("agent"), value)
	case reflect.String:
		v.SetString("seed")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint64:
		v.SetUint(7)
	case reflect.Float64:
		v.SetFloat(7.25)
	default:
		t.Fatalf("unaccounted fixture shape: %v", v.Type())
	}
}

func snapshotHeartbeatField(v reflect.Value, path []string) reflect.Value {
	for _, name := range path {
		for v.Kind() != reflect.Struct {
			switch v.Kind() {
			case reflect.Pointer:
				v = v.Elem()
			case reflect.Slice:
				v = v.Index(0)
			case reflect.Map:
				v = v.MapIndex(reflect.ValueOf("agent"))
			default:
				panic("field path does not reach a struct")
			}
		}
		v = v.FieldByName(name)
	}
	return v
}

func TestSnapshotHeartbeatCallerStorageMutation(t *testing.T) {
	for _, kind := range []string{"pointer", "map value", "map replacement", "slice element", "nested slice"} {
		t.Run(kind, func(t *testing.T) {
			var snap wslive.Snapshot
			snapshotHeartbeatSeed(t, reflect.ValueOf(&snap).Elem())
			snapshotHeartbeatMutation(t, snap, func(s *wslive.Snapshot) {
				switch kind {
				case "pointer":
					*s.Usage.Context.Tokens++
				case "map value":
					s.ObservedAgents["agent"].Current.Model = "new model"
				case "map replacement":
					s.ObservedAgents["agent"] = nil
				case "slice element":
					s.Commands[0].Name = "new command"
				case "nested slice":
					s.Lead.ToolGap.Batches[0].Names[0] = "new tool"
				}
			})
		})
	}
}
