package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdoc"
)

func TestImplBranchStalenessScan(t *testing.T) {
	t.Parallel()

	ineligible := []*wsdoc.TicketOwnership{nil, {Level: wsdoc.OwnershipUnowned}, {Level: wsdoc.OwnershipRemote, ImplBranch: "remote"}, {Level: wsdoc.OwnershipSelf}, {Level: wsdoc.OwnershipUnknown, ImplBranch: "unknown"}}
	calls := 0
	runner := occupiedRootRunner(func(_ context.Context, root string, args ...string) ([]byte, error) {
		calls++
		return nil, errors.New("unexpected scan")
	})
	annotateImplBranchStaleness(context.Background(), runner, "/repo", ineligible...)
	if calls != 0 {
		t.Fatalf("ineligible scan calls = %d", calls)
	}
	for _, o := range ineligible {
		if o != nil && (o.ImplBranchExists != nil || o.LeaseStale != nil) {
			t.Fatal("ineligible annotation", o)
		}
	}
	for _, fail := range []bool{false, true} {
		owners := append([]*wsdoc.TicketOwnership{}, ineligible...)
		for _, branch := range []string{"local", "tracking", "missing", "sub", "local"} {
			owners = append(owners, &wsdoc.TicketOwnership{Level: wsdoc.OwnershipLocal, ImplBranch: branch})
		}
		calls = 0
		runner = occupiedRootRunner(func(_ context.Context, root string, args ...string) ([]byte, error) {
			calls++
			want := []string{"for-each-ref", "--format=%(refname)", "refs/heads/local", "refs/heads/missing", "refs/heads/sub", "refs/heads/tracking", "refs/remotes/origin/local", "refs/remotes/origin/missing", "refs/remotes/origin/sub", "refs/remotes/origin/tracking"}
			if root != "/repo" || !reflect.DeepEqual(args, want) {
				t.Fatalf("scan %s %q", root, args)
			}
			if fail {
				return nil, errors.New("scan failed")
			}
			return []byte("refs/heads/local\nrefs/remotes/origin/tracking\nrefs/heads/sub/x\n"), nil
		})
		annotateImplBranchStaleness(context.Background(), runner, "/repo", owners...)
		if calls != 1 {
			t.Fatalf("calls = %d", calls)
		}
		for i, o := range owners {
			if o == nil {
				continue
			}
			if fail || i < len(ineligible) {
				if o.ImplBranchExists != nil || o.LeaseStale != nil {
					t.Fatal("unexpected annotation", o)
				}
				continue
			}
			exists := o.ImplBranch == "local" || o.ImplBranch == "tracking"
			if o.ImplBranchExists == nil || *o.ImplBranchExists != exists || o.LeaseStale == nil || *o.LeaseStale == exists {
				t.Fatalf("wrong annotation: %+v", o)
			}
		}
	}
}

func TestQueryImplBranchStaleness(t *testing.T) {
	t.Parallel()

	for _, mode := range []string{"missing", "local", "tracking", "remote"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			e, c := newInitializedIxEnv(t)
			holder := c
			if mode == "remote" {
				holder = e.clone("holder", "b@example.com")
			}
			branch := "impl/develop/" + stemAlpha
			holder.git("checkout", "--quiet", "-b", branch)
			holder.acquire(stemAlpha)
			if mode == "remote" {
				e.clock.Advance(2 * time.Minute)
			}
			if mode == "tracking" {
				c.git("update-ref", "refs/remotes/origin/"+branch, "HEAD")
			}
			if mode != "local" {
				holder.git("checkout", "--quiet", "develop")
				holder.git("branch", "-D", branch)
			}
			for _, point := range []bool{false, true} {
				args := map[string]any{"format": "json"}
				if point {
					args["ticket_stem"] = stemAlpha
				}
				raw := c.mustCall("tickets.query", args)
				var ticket wsdoc.TicketInfo
				if point {
					if err := json.Unmarshal([]byte(raw), &ticket); err != nil {
						t.Fatalf("resolve json: %v\n%s", err, raw)
					}
				} else {
					ticket = c.queryJSON()[stemAlpha]
				}
				o := ticket.Ownership
				if o == nil {
					t.Fatal("missing ownership")
				}
				if mode == "remote" {
					if o.Level != wsdoc.OwnershipRemote || o.ImplBranchExists != nil || o.LeaseStale != nil || strings.Contains(raw, "impl_branch_exists") || strings.Contains(raw, "lease_stale") {
						t.Fatalf("remote annotated: %s", raw)
					}
				} else {
					exists := mode != "missing"
					if o.ImplBranchExists == nil || *o.ImplBranchExists != exists || o.LeaseStale == nil || *o.LeaseStale == exists {
						t.Fatalf("wrong ownership: %+v", o)
					}
					var value any
					if err := json.Unmarshal([]byte(raw), &value); err != nil {
						t.Fatal(err)
					}
				}
				delete(args, "format")
				text := c.mustCall("tickets.query", args)
				if strings.Contains(text, "stale: impl branch missing locally") != (mode == "missing") {
					t.Fatalf("wrong text: %s", text)
				}
			}
			if mode == "missing" {
				// The caller still holds the stale self lease on develop.
				status := c.mustCall("git.status", map[string]any{"format": "json"})
				if strings.Contains(status, "impl_branch_exists") || strings.Contains(status, "lease_stale") {
					t.Fatalf("status annotated: %s", status)
				}
			}
		})
	}
}
