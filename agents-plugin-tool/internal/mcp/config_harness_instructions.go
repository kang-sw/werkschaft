package mcp

func harnessInstructionsEntry(key string) configKeyEntry {
	return configKeyEntry{Key: key, WriterTool: "config.tune", ResetTool: "config.tune",
		SelectorFields: []tuningField{{Name: "scope", Description: "Storage scope: global only.", Enum: []string{"global"}}},
		NoAgentVisible: true, ResolverBacked: true, Structured: true}
}
