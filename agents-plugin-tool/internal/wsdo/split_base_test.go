package wsdo

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The exact refusal text used below deliberately contains a double-space
// path segment: ordinary formatting collapses whitespace via formatOneLine,
// so verbatim passthrough is observable byte-for-byte.
const splitBaseExactTestRefusal = "fs.read: refused in a split session (the session root and cwd differ)\n" +
	"session root: /tmp/a  b/root\n" +
	"cwd: /tmp/a  b/root/sub\n" +
	"Retry with an explicit absolute path."

func splitBaseInvoke(exact string) InvokeFunc {
	return func(_ context.Context, req CallRequest) CallResult {
		if exact != "" {
			return CallResult{Err: errors.New(exact), SplitBaseRefusal: exact, Summary: exact}
		}
		return CallResult{Err: errors.New("boom ordinary"), Summary: "boom ordinary"}
	}
}

func TestSplitBaseRuntimeRefusalExactPassthrough(t *testing.T) {
	for _, tc := range []struct {
		name string
		code string
		want string // expected SplitBaseRefusal ("" = ordinary formatting)
	}{
		{"uncaught escapes verbatim even with trace", "return ws.echo({});", splitBaseExactTestRefusal},
		{"caught refusal is a normal success", "try { ws.echo({}); } catch (e) { return e.message; }", ""},
		{"rethrown same error object escapes verbatim", "try { ws.echo({}); } catch (e) { throw e; }", splitBaseExactTestRefusal},
		{"new error with same text is ordinary", "try { ws.echo({}); } catch (e) { throw new Error(e.message); }", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Run(context.Background(), RunOptions{
				Code: tc.code, Trace: true, ToolPaths: []string{"echo"},
				Invoke: splitBaseInvoke(splitBaseExactTestRefusal),
			})
			if result.SplitBaseRefusal != tc.want {
				t.Fatalf("SplitBaseRefusal = %q, want %q", result.SplitBaseRefusal, tc.want)
			}
			if tc.want != "" {
				if result.Err == nil {
					t.Fatal("Err = nil, want the refusal error")
				}
				if result.Formatted != tc.want {
					t.Fatalf("Formatted = %q, want exact refusal %q", result.Formatted, tc.want)
				}
				if strings.Contains(result.Formatted, "--- trace") || strings.Contains(result.Formatted, "error:") {
					t.Fatalf("Formatted = %q, want no header/trace wrapping", result.Formatted)
				}
				if got := FormatResult(result, true, DefaultLimits(), nil); got != tc.want {
					t.Fatalf("FormatResult = %q, want exact refusal %q", got, tc.want)
				}
				return
			}
			if tc.name == "caught refusal is a normal success" {
				if result.Err != nil {
					t.Fatalf("Err = %v, want caught refusal to succeed", result.Err)
				}
				if !strings.Contains(result.Formatted, "/tmp/a  b/root") {
					t.Fatalf("Formatted = %q, want caught message returned verbatim", result.Formatted)
				}
				return
			}
			// Ordinary error formatting is unchanged.
			if result.Err == nil || !strings.HasPrefix(result.Formatted, "error:") {
				t.Fatalf("Formatted = %q, want ordinary error formatting", result.Formatted)
			}
		})
	}
}

func TestSplitBaseOrdinaryErrorFormattingUnchanged(t *testing.T) {
	result := Run(context.Background(), RunOptions{
		Code: "return ws.echo({});", Trace: true, ToolPaths: []string{"echo"},
		Invoke: splitBaseInvoke(""),
	})
	if result.SplitBaseRefusal != "" {
		t.Fatalf("SplitBaseRefusal = %q, want empty", result.SplitBaseRefusal)
	}
	if !strings.HasPrefix(result.Formatted, "error:") || !strings.Contains(result.Formatted, "--- trace (1 calls") {
		t.Fatalf("Formatted = %q, want ordinary error + trace formatting", result.Formatted)
	}
	// A typed refusal whose Err does not escape as primary never formats
	// verbatim through FormatError/FormatResult.
	if got := FormatResult(Result{Err: errors.New("x"), SplitBaseRefusal: splitBaseExactTestRefusal}, false, DefaultLimits(), nil); got != splitBaseExactTestRefusal {
		t.Fatalf("FormatResult with typed refusal = %q, want verbatim", got)
	}
}

func TestSplitBaseOmissionProvenShapes(t *testing.T) {
	cases := []struct {
		name string
		code string
		want bool
	}{
		{"complete object literal", "ws.echo({path: 'x'});", true},
		{"object literal dynamic values", "ws.echo({path: p});", true},
		{"no arguments", "ws.echo();", true},
		{"undefined argument", "ws.echo(undefined);", true},
		{"whole-arg variable", "ws.echo(o);", false},
		{"top-level spread", "ws.echo(...args);", false},
		{"object spread only", "ws.echo({...o});", false},
		{"literal before spread", "ws.echo({path: 'x', ...o});", false},
		{"literal after spread", "ws.echo({...o, path: 'x'});", false},
		{"computed key", "ws.echo({[k]: 'x'});", false},
		{"shorthand dynamic value", "ws.echo({path});", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			script, _, err := Validate(tc.code, nil, DefaultLimits())
			if err != nil {
				t.Fatalf("Validate(%q): %v", tc.code, err)
			}
			if len(script.Calls) != 1 {
				t.Fatalf("Validate(%q) calls = %d, want 1", tc.code, len(script.Calls))
			}
			if got := script.Calls[0].OmissionProven(); got != tc.want {
				t.Fatalf("OmissionProven(%q) = %v, want %v (shape %v)", tc.code, got, tc.want, script.Calls[0].ArgShape)
			}
		})
	}
}
