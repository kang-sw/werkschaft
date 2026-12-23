package main

import (
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"testing"
)

func TestNativeAutoDashboardRunnerWiring(t *testing.T) {
	// This boundary check protects the injected callback without launching a
	// real CLI or exposing runner internals solely for a cmd package test.
	file, err := parser.ParseFile(token.NewFileSet(), "dashboard_runner.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	wired := false
	modeParam := false
	workflowModePasses := 0
	ast.Inspect(file, func(node ast.Node) bool {
		kv, ok := node.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		name, ok := kv.Key.(*ast.Ident)
		if !ok || name.Name != "LeadNativeAutoAllowedToolsWithMode" {
			return true
		}
		ast.Inspect(kv.Value, func(inner ast.Node) bool {
			switch inner := inner.(type) {
			case *ast.FuncLit:
				if inner.Type.Params != nil {
					for _, field := range inner.Type.Params.List {
						for _, param := range field.Names {
							if param.Name == "mode" {
								modeParam = true
							}
						}
					}
				}
			case *ast.CallExpr:
				sel, ok := inner.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "ClaudeNativeAutoAllowedTools" {
					wired = true
				}
			case *ast.KeyValueExpr:
				key, ok := inner.Key.(*ast.Ident)
				value, isIdent := inner.Value.(*ast.Ident)
				if ok && isIdent && key.Name == "WorkflowMode" && value.Name == "mode" {
					workflowModePasses++
				}
			}
			return true
		})
		return false
	})
	if !wired {
		t.Fatal("dashboard runner does not inject the canonical native auto inventory")
	}
	if !modeParam {
		t.Fatal("native auto callback does not capture the workflow mode")
	}
	// The captured mode must reach the canonical inventory builder: the
	// ProxyHello pass and the ServerOptions pass feeding
	// ClaudeNativeAutoAllowedTools are the two WorkflowMode: mode sites.
	if workflowModePasses != 2 {
		t.Fatalf("native auto callback propagates WorkflowMode: mode at %d sites, want 2 (hello and options)", workflowModePasses)
	}
}
func TestNativeAutoProxyOptionsReadLiveTrustedCallback(t *testing.T) {
	h := &proxyHost{logw: io.Discard}
	strategy := "manual"
	hello := wsdashboard.ProxyHello{Cwd: t.TempDir(), Conversation: "trusted", ApprovalStrategy: func() string { return strategy }}
	opts := h.mcpOptions(hello)
	if opts.ApprovalStrategy == nil || opts.ApprovalStrategy() != "manual" {
		t.Fatal("proxy dropped callback")
	}
	strategy = "native_auto"
	if opts.ApprovalStrategy() != "native_auto" {
		t.Fatal("proxy snapshotted callback")
	}
	strategy = "manual"
	if opts.ApprovalStrategy() != "manual" {
		t.Fatal("proxy lost revocation")
	}
}
