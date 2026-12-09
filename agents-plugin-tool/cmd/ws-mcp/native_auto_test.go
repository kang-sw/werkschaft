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
	ast.Inspect(file, func(node ast.Node) bool {
		kv, ok := node.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		name, ok := kv.Key.(*ast.Ident)
		if !ok || name.Name != "LeadNativeAutoAllowedTools" {
			return true
		}
		ast.Inspect(kv.Value, func(inner ast.Node) bool {
			call, ok := inner.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "ClaudeNativeAutoAllowedTools" {
				wired = true
			}
			return true
		})
		return false
	})
	if !wired {
		t.Fatal("dashboard runner does not inject the canonical native auto inventory")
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
