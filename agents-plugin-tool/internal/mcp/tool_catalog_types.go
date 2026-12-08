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
	Description string
}

// ToolCatalogEntry is compiled metadata shared by discovery and documentation.
type ToolCatalogEntry struct {
	Name           string
	TSPath         string
	Tier           ToolTier
	DevOnly        bool
	Brief          string
	ReturnType     string
	ReturnShape    string // Response documentation only; signatures retain ReturnType.
	HasFormatParam bool
	Params         []ToolCatalogParam
}
