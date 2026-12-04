package mcp

import (
	"strconv"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var (
	werkWebResearchKey = declaredConfigKey{
		Key:          wsconfig.ItemWerkWebResearch,
		Type:         declaredTypeEnum,
		Enum:         append([]string(nil), wsconfig.WerkWebResearchModes...),
		Description:  "Web research helper activation: auto when provider search is unavailable, off, or always.",
		DefaultScope: wsconfig.ScopeGlobal,
		Default:      wsconfig.DefaultWerkWebResearchMode,
		DefaultValue: wsconfig.DefaultWerkWebResearchMode,
	}
	werkWebResearchMaxUsesKey = declaredConfigKey{
		Key:          wsconfig.ItemWerkWebResearchMaxUses,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(1),
		Description:  "Maximum web research helper invocations per turn, including failed and running attempts.",
		DefaultScope: wsconfig.ScopeGlobal,
		Default:      strconv.Itoa(wsconfig.DefaultWerkWebResearchMaxUses),
		DefaultValue: int64(wsconfig.DefaultWerkWebResearchMaxUses),
	}
	werkWebResearchSyncWindowSecondsKey = declaredConfigKey{
		Key:          wsconfig.ItemWerkWebResearchSyncWindowSeconds,
		Type:         declaredTypeInteger,
		Minimum:      int64Ptr(1),
		Description:  "Seconds to wait synchronously before web research continues asynchronously.",
		DefaultScope: wsconfig.ScopeGlobal,
		Default:      strconv.Itoa(wsconfig.DefaultWerkWebResearchSyncWindowSeconds),
		DefaultValue: int64(wsconfig.DefaultWerkWebResearchSyncWindowSeconds),
	}
)

var werkWebResearchKeys = []declaredConfigKey{werkWebResearchKey, werkWebResearchMaxUsesKey, werkWebResearchSyncWindowSecondsKey}
