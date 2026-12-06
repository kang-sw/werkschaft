package mcp

import "github.com/kang-sw/devenv/internal/wsconfig"

var computerUsePathKey = declaredConfigKey{
	Key: wsconfig.ComputerUsePathKey, Type: declaredTypeString,
	DefaultScope: wsconfig.ScopeGlobal, Default: "", DefaultValue: "",
	Description: "Absolute path to a local gotto-hando >=0.2.1 binary. Global only; an empty value uses the pinned cache, then the daemon PATH.",
}

var computerUseMirrorKey = declaredConfigKey{
	Key: wsconfig.ComputerUseMirrorKey, Type: declaredTypeString,
	DefaultScope: wsconfig.ScopeGlobal, Default: "", DefaultValue: "",
	Description: "HTTPS base URL for pinned gotto-hando release assets and SHA256SUMS. Embedded SHA-256 digests remain authoritative. Global only; empty uses GitHub Releases.",
}
