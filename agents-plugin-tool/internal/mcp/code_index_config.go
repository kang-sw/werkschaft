package mcp

import "github.com/kang-sw/devenv/internal/wsconfig"

var codeIndexEnabledKey = declaredConfigKey{
	Key: wsconfig.ItemCodeIndexEnabled, Type: declaredTypeBoolean,
	DefaultScope: wsconfig.ScopeGlobal, Default: "true", DefaultValue: true,
	Description: "Build the machine-shared symbol index that fs.grep kind and match_in search. Global only; builtin true. Set false to fall back to plain text search.",
}

var codeIndexGrammarMirrorURLKey = declaredConfigKey{
	Key: wsconfig.ItemCodeIndexGrammarMirrorURL, Type: declaredTypeString,
	DefaultScope: wsconfig.ScopeGlobal, Default: "", DefaultValue: "",
	Description: "HTTPS base URL that mirrors the pinned code index grammar pack. Embedded SHA-256 digests remain authoritative; a non-HTTPS value is refused at write and skipped with a note at use. Global only; empty uses the official release.",
}

var codeIndexGrammarLocalDirKey = declaredConfigKey{
	Key: wsconfig.ItemCodeIndexGrammarLocalDir, Type: declaredTypeString,
	DefaultScope: wsconfig.ScopeGlobal, Default: "", DefaultValue: "",
	Description: "Absolute local directory holding code index grammar blobs, verified against the embedded SHA256SUMS before use. Global only; empty uses the managed cache.",
}

// codeIndexKeys lists the code index knobs for every built-in registration site.
var codeIndexKeys = []declaredConfigKey{codeIndexEnabledKey, codeIndexGrammarMirrorURLKey, codeIndexGrammarLocalDirKey}

// codeIndexConfigEntries projects the code index knobs onto registry rows. They
// are global-only, which is also what makes them lead-only.
func codeIndexConfigEntries() []configKeyEntry {
	entries := make([]configKeyEntry, 0, len(codeIndexKeys))
	for _, k := range codeIndexKeys {
		entry := k.entry()
		entry.RequiresLeadAuthority = wsconfig.GlobalOnly(k.Key)
		entries = append(entries, entry)
	}
	return entries
}
