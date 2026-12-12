package wsreview

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseEntriesAndValidateEntry(t *testing.T) {
	entries := []Entry{{Base: "abcdef0", Head: "abcdef1", Verdict: "pass"}, {Base: "abcdef0", Head: "abcdef2", Verdict: "block", Ref: "ticket"}}
	content := "# banner\nmalformed\n" + formatEntry(entries[0]) + formatEntry(entries[1])
	if got := ParseEntries(content); !reflect.DeepEqual(got, entries) {
		t.Fatalf("entries=%+v", got)
	}
	for _, e := range entries {
		if err := ValidateEntry(e); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []Entry{{Base: "bad", Head: "abcdef1", Verdict: "pass"}, {Base: "abcdef0", Head: "abcdef1", Verdict: "block"}, {Base: "abcdef0", Head: "abcdef1", Verdict: "pass", Ref: "two words"}} {
		if err := ValidateEntry(e); err == nil {
			t.Fatalf("accepted %+v", e)
		}
	}
}

type stampInspectionFailureRunner struct{}

func (stampInspectionFailureRunner) RunGit(_ context.Context, _ string, args ...string) ([]byte, error) {
	if args[0] == "rev-parse" {
		return []byte(strings.Repeat("a", 40)), nil
	}
	return nil, fmt.Errorf("inspection failed")
}

func TestCheckStampOrderInspectionFailureAndDuplicate(t *testing.T) {
	root := t.TempDir()
	e := Entry{Base: "abcdef0", Head: "abcdef1", Verdict: "pass"}
	if duplicate, err := CheckStampOrder(context.Background(), stampInspectionFailureRunner{}, root, e); duplicate || err == nil || !strings.Contains(err.Error(), "unresolvable object") {
		t.Fatalf("duplicate=%v err=%v", duplicate, err)
	}
	if err := os.MkdirAll(filepath.Dir(LedgerPath(root)), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LedgerPath(root), []byte(formatEntry(e)+formatEntry(Entry{Base: "abcdef1", Head: "abcdef2", Verdict: "block", Ref: "ticket"})), 0644); err != nil {
		t.Fatal(err)
	}
	if duplicate, err := CheckStampOrder(context.Background(), stampInspectionFailureRunner{}, root, e); !duplicate || err != nil {
		t.Fatalf("duplicate=%v err=%v", duplicate, err)
	}
}
