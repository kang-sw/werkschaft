package mcp

import "testing"

func BenchmarkDaemonHotPathToolInputSchema(b *testing.B) {
	// Exercise a small ordinary schema, an agent schema and a walk schema.
	for _, name := range []string{"fs.read", "agent.spawn", "fs.grep"} {
		b.Run(name, func(b *testing.B) {
			if schema := toolInputSchema(name); schema == nil {
				b.Fatalf("missing input schema for %q", name)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if schema := toolInputSchema(name); schema == nil {
					b.Fatalf("missing input schema for %q", name)
				}
			}
		})
	}
}
