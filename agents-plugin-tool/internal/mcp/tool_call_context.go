package mcp

import (
	"context"

	"github.com/kang-sw/devenv/internal/wslive"
)

type toolCallContextKey struct{}

// withToolCallContext captures metadata before validation removes its aliases.
// Always shadow the parent value, including with an empty reason: nested calls
// belong to their own invocation, never to an enclosing call or script.
func withToolCallContext(ctx context.Context, name string, arguments map[string]any) context.Context {
	_, properties := toolArgumentSchema(name, arguments)
	return context.WithValue(ctx, toolCallContextKey{}, wslive.ToolInputSummary(arguments, properties))
}

func toolCallReason(ctx context.Context) string {
	reason, _ := ctx.Value(toolCallContextKey{}).(string)
	return reason
}
