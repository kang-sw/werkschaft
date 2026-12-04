package wsconfig

import (
	"encoding/json"
	"testing"
)

func TestScopedShowStructuredPrecedence(t *testing.T) {
	r, opts := newRepoTestResolver(t, nil)
	const key = "worktree.profile.sample"
	for _, scope := range []Scope{ScopeGlobal, ScopeRepo, ScopeProject} {
		if err := r.SetStructured(key, json.RawMessage(`{"source":"`+string(scope)+`"}`), scope); err != nil {
			t.Fatal(err)
		}
	}
	for _, scope := range []Scope{ScopeProject, ScopeRepo, ScopeGlobal} {
		view, err := ScopedShow(&r, opts, "")
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, row := range view.ResolvedOverrides {
			if row.Key != key {
				continue
			}
			count++
			var object struct {
				Source Scope `json:"source"`
			}
			if err := json.Unmarshal(row.StructuredValue, &object); err != nil {
				t.Fatal(err)
			}
			if row.Scope != scope || row.Value != "<object>" || object.Source != scope {
				t.Fatalf("row: %+v want source %s", row, scope)
			}
		}
		if count != 1 {
			t.Fatalf("got %d rows for %s", count, key)
		}
		if err := r.UnsetStructured(key, scope); err != nil {
			t.Fatal(err)
		}
	}
}
