package mcp

import "strings"

// isDevBuild uses the running server version, never the connecting plugin's version.
func isDevBuild(version string) bool {
	return version == "" || version == "dev" || strings.Contains(version, "-dev")
}

func (s *Server) toolSchemaVisible(name string) bool {
	meta, _ := ToolCatalogMetadata(name)
	return toolSchemaVisible(meta, s.version)
}

func toolSchemaVisible(meta ToolCatalogEntry, version string) bool {
	return !meta.DevOnly || isDevBuild(version)
}
