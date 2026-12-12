package mcp

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsreview"
	"strconv"
)

// Policy precedence is owned by wsreview.ResolveCheckpointPolicy.
var (
	reviewWatermarkModeKey = declaredConfigKey{
		Key:          wsconfig.ItemReviewWatermarkMode,
		Type:         declaredTypeEnum,
		Enum:         []string{"off", "nudge", "require"},
		Description:  "Review watermark policy: off disables notices and sweep handoffs; nudge (default) never refuses a merge and, once either threshold is reached after a merge lands on the review track, hands off an immediate official range sweep; require refuses merges into the review track when either threshold is reached.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      "nudge",
		DefaultValue: "nudge",
	}
	reviewWatermarkMergesKey = declaredConfigKey{
		Key:          wsconfig.ItemReviewWatermarkMerges,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(1),
		Description:  "Unreviewed merge threshold for the review watermark. Explicit config overrides the local review file's threshold.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      strconv.Itoa(wsreview.DefaultMergesThreshold),
		DefaultValue: int64(wsreview.DefaultMergesThreshold),
	}
	reviewWatermarkLinesKey = declaredConfigKey{
		Key:          wsconfig.ItemReviewWatermarkLines,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(1),
		Description:  "Unreviewed net-line threshold for the review watermark. Explicit config overrides the local review file's threshold.",
		DefaultScope: wsconfig.ScopeProject,
		Default:      strconv.Itoa(wsreview.DefaultLinesThreshold),
		DefaultValue: int64(wsreview.DefaultLinesThreshold),
	}
)

var reviewWatermarkKeys = []declaredConfigKey{reviewWatermarkModeKey, reviewWatermarkMergesKey, reviewWatermarkLinesKey}
