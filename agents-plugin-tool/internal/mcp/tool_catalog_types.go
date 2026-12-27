package mcp

// ToolTier controls whether a tool is direct, eagerly cataloged, or on demand.
type ToolTier int

const (
	ToolTierDirect   ToolTier = 0
	ToolTierCore     ToolTier = 1
	ToolTierOnDemand ToolTier = 2
)

// ToolCatalogParam retains TypeScript signature and detail metadata.
type ToolCatalogParam struct {
	Name        string
	TSType      string
	Optional    bool
	Description string // Full .d.ts prose, also when WireOmit or WireDesc changes tools/list.
	// WireDesc is a parameter's static @wireDesc tools/list schema description;
	// ws/doc restores Description while the visible schema still carries it (any
	// other visible description is a runtime rewrite and wins).
	WireDesc string
	// WireOmit marks a @wireOmit parameter: tools/list omits its schema
	// description, while ws/doc restores Description when the visible schema
	// still lacks one (any visible description is a runtime rewrite and wins).
	WireOmit bool
}

// ToolCatalogEntry is compiled metadata shared by discovery and documentation.
type ToolCatalogEntry struct {
	Name        string
	TSPath      string
	Tier        ToolTier
	DevOnly     bool
	Brief       string
	ReturnType  string
	ReturnShape string // Response documentation only; signatures retain ReturnType.
	// CatalogReturn is the opt-in (@catalogReturn) anonymous inline TS return
	// type that only RenderBriefCatalog (<tool-catalog>) renders. Empty keeps
	// ReturnType there; ws/doc signatures, ReturnType and ws/do JSON format
	// injection never read it.
	CatalogReturn string
	// WireDesc is the static @wireDesc tools/list description and DocDescription
	// the full .d.ts prose ws/doc shows instead. Both are empty without the tag,
	// in which case the wire description is the full prose.
	WireDesc       string
	DocDescription string
	HasFormatParam bool
	Params         []ToolCatalogParam
}
