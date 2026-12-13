package wsdo

import (
	"context"
	"errors"
	"fmt"
)

// DefaultCallPayloadBytes is the inner ws/do read ceiling (4 MiB). It equals
// DefaultLimits().MaxStringBytes so a script can join any payload it was given.
const DefaultCallPayloadBytes = 4 << 20

// ErrPayloadCeiling marks a fail-closed inner read whose payload exceeds the
// CallBudget ceiling. Errors from CallBudget.Exceeded wrap it.
var ErrPayloadCeiling = errors.New("ws/do inner payload ceiling exceeded")

// CallBudget marks a host tool dispatch made from inside a ws/do script.
//
// Inner values live in the script heap and reach the model context only when
// the script returns them, so data-read tools that see a CallBudget replace
// their direct-MCP truncation caps (bytes, lines, line cuts) with one lossless
// ceiling of MaxPayloadBytes. Without explicit byte-cap arguments a payload
// over the ceiling fails closed (Exceeded) instead of returning a silently
// truncated slice. An explicit byte-cap argument (max_bytes, bytes) still
// authorizes a truncated slice, clamped to MaxPayloadBytes (Clamp). Window
// arguments (offset, limit, from_byte ...) select a window that is returned
// losslessly up to the ceiling or fails closed. Count/page defaults that
// already surface continuation (next_offset, truncated) stay unchanged.
//
// Absence of a CallBudget (CallBudgetFrom ok=false) means a direct MCP call,
// whose existing caps must stay untouched.
type CallBudget struct {
	// MaxPayloadBytes bounds one inner tool payload; <= 0 selects
	// DefaultCallPayloadBytes.
	MaxPayloadBytes int
}

// DefaultCallBudget returns the production inner-call ceiling.
func DefaultCallBudget() CallBudget {
	return CallBudget{MaxPayloadBytes: DefaultCallPayloadBytes}
}

type callBudgetKey struct{}

// WithCallBudget returns ctx carrying b for host tool handlers.
func WithCallBudget(ctx context.Context, b CallBudget) context.Context {
	return context.WithValue(ctx, callBudgetKey{}, b.normalized())
}

// CallBudgetFrom reports the ws/do budget carried by ctx. ok is false for
// direct MCP calls and for a nil ctx.
func CallBudgetFrom(ctx context.Context) (CallBudget, bool) {
	if ctx == nil {
		return CallBudget{}, false
	}
	b, ok := ctx.Value(callBudgetKey{}).(CallBudget)
	return b, ok
}

func (b CallBudget) normalized() CallBudget {
	if b.MaxPayloadBytes <= 0 {
		b.MaxPayloadBytes = DefaultCallPayloadBytes
	}
	return b
}

// Max returns the effective payload ceiling in bytes.
func (b CallBudget) Max() int {
	return b.normalized().MaxPayloadBytes
}

// Clamp bounds an explicit caller byte cap to (0, Max()]. A missing or
// non-positive request (n <= 0) selects Max().
func (b CallBudget) Clamp(n int) int {
	limit := b.Max()
	if n <= 0 || n > limit {
		return limit
	}
	return n
}

// Fits reports whether a payload of size bytes is within the ceiling.
func (b CallBudget) Fits(size int) bool {
	return size <= b.Max()
}

// Exceeded builds the actionable fail-closed error for tool. size is the full
// payload size in bytes; a negative size means a bounded or streamed read
// stopped past the ceiling, reported as "more than" the ceiling. narrowing
// names the tool's own chunking or narrowing arguments (for example
// "offset/limit, or max_bytes for a truncated slice"); empty means the tool has
// none. The message never includes payload content.
func (b CallBudget) Exceeded(tool string, size int, narrowing string) error {
	limit := b.Max()
	sizeText := fmt.Sprintf("%d bytes", size)
	if size < 0 {
		sizeText = fmt.Sprintf("more than %d bytes", limit)
	}
	advice := "; it has no chunking arguments - narrow the request or read it outside ws/do"
	if narrowing != "" {
		advice = "; narrow or chunk it with " + narrowing
	}
	return fmt.Errorf("%s: %w: payload of %s exceeds %d bytes (%s); nothing was returned%s",
		tool, ErrPayloadCeiling, sizeText, limit, humanBytes(limit), advice)
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10 && n%(1<<10) == 0:
		return fmt.Sprintf("%d KiB", n>>10)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
