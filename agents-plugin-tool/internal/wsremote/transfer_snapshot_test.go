package wsremote

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

// This also runs on Windows, where Sync on an os.Open handle fails with
// access denied. Approval publication must follow a successful writable flush.
func TestTransferApprovalSnapshotSurvivesStoreRestart(t *testing.T) {
	f := newTransferFixture(t)
	held := f.hold(t)
	opts := f.s.opts
	dir := f.s.dir
	if err := f.s.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	f.s, err = Open(dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.s.Close() })
	f.configureTransfer()
	f.s.mu.Lock()
	restored := f.s.transfers[held.ID]
	f.s.mu.Unlock()
	if restored.Status != "pending_approval" || len(restored.Attachments) != 1 {
		t.Fatalf("restored approval: %+v", restored)
	}
	data, err := os.ReadFile(restored.Attachments[0].SnapshotPath)
	if err != nil || !bytes.Equal(data, []byte("original frozen content")) {
		t.Fatalf("snapshot bytes: %q %v", data, err)
	}
}

// Audit both packages on every platform, since Unix permits a read-only Sync
// and cannot expose the Windows FlushFileBuffers access requirement at runtime.
func TestAttachmentFilesNeverSyncReadOnlyOpen(t *testing.T) {
	for _, dir := range []string{".", "../wsattach"} {
		paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(n ast.Node) bool {
				fn, ok := n.(*ast.FuncDecl)
				if !ok {
					return true
				}
				readOnly := map[string]bool{}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					assign, ok := n.(*ast.AssignStmt)
					if !ok || len(assign.Rhs) != 1 || len(assign.Lhs) == 0 {
						return true
					}
					call, ok := assign.Rhs[0].(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Open" {
						return true
					}
					pkg, ok := sel.X.(*ast.Ident)
					handle, handleOK := assign.Lhs[0].(*ast.Ident)
					if ok && handleOK && pkg.Name == "os" {
						readOnly[handle.Name] = true
					}
					return true
				})
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Sync" {
						return true
					}
					handle, ok := sel.X.(*ast.Ident)
					if ok && readOnly[handle.Name] {
						t.Errorf("%s %s syncs read-only handle %s", path, fn.Name.Name, handle.Name)
					}
					return true
				})
				return false
			})
		}
	}
}
