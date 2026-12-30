package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// TestComputerUseSnapshotProxyOptions pins the in-process hello -> server
// options pass-through of both desktop-control launch snapshot bits.
func TestComputerUseSnapshotProxyOptions(t *testing.T) {
	h := &proxyHost{logw: io.Discard}
	for _, snap := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		hello := wsdashboard.ProxyHello{Cwd: t.TempDir(), Conversation: "trusted", ComputerUseAccess: snap[0], ComputerUseRemoteAccess: snap[1]}
		opts := h.mcpOptions(hello)
		if opts.ComputerUseAccess != snap[0] || opts.ComputerUseRemoteAccess != snap[1] {
			t.Fatalf("hello local=%v remote=%v -> options local=%v remote=%v", snap[0], snap[1], opts.ComputerUseAccess, opts.ComputerUseRemoteAccess)
		}
	}
}

// TestComputerUseSnapshotNativeAutoHello checks that the native-auto hello
// built from the record preserves the caller-projected effective remote bit.
func TestComputerUseSnapshotNativeAutoHello(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "dashboard_runner.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var access, profile, direct bool
	ast.Inspect(file, func(node ast.Node) bool {
		kv, ok := node.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "ComputerUseRemoteAccess" {
			return true
		}
		// wsagent supplies the effective launch snapshot for fresh starts and held
		// rejoins; gating on the desired profile here would revoke held access.
		if sel, ok := kv.Value.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == "rec" {
				direct = sel.Sel.Name == "ComputerUseRemoteAccess"
			}
		}
		ast.Inspect(kv.Value, func(inner ast.Node) bool {
			if sel, ok := inner.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "rec" {
					access = access || sel.Sel.Name == "ComputerUseRemoteAccess"
					profile = profile || sel.Sel.Name == "ComputerUseRemoteProfile"
				}
			}
			return true
		})
		return false
	})
	if !direct || !access || profile {
		t.Fatalf("native-auto hello remote snapshot direct=%v reads rec.ComputerUseRemoteAccess=%v rec.ComputerUseRemoteProfile=%v; want direct effective access without desired profile gating", direct, access, profile)
	}
}
