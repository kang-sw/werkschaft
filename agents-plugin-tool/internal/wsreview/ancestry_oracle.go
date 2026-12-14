package wsreview

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// maxAncestryGraphCommits bounds the one commit-graph read per resolve call. A
// rewritten or very old lower bound must not make the read grow with the whole
// repository history; past the cap the oracle answers from per-pair checks.
const maxAncestryGraphCommits = 20000

// ancestryGraphCap is the effective --max-count; tests lower it to exercise
// truncation without a 20000-commit fixture.
var ancestryGraphCap = maxAncestryGraphCommits

// ancestryOracle answers "x <= y" (x is an ancestor of, or equal to, y) for one
// ResolveLedgerState / CheckStampOrder call. Measured cost of one
// `git merge-base --is-ancestor` is ~11 ms on macOS, so per-pair subprocesses
// per entry are not acceptable for long epochs: the oracle resolves the tip
// once, reads the commit graph between a lower bound L and the tip once, and
// answers most queries in memory.
//
// Exactness. R is the set of commits reachable from tip but not from L, each
// with its parents and its --topo-order index (children before parents).
//   - y in R, x in R: every node on a path y -> x reaches x and is reachable
//     from tip, so it is not reachable from L (else x would be) and lies in R;
//     it is also a proper descendant of x, so its topo index is below x's.
//     A DFS from y over parents restricted to R and pruned past x's index is
//     therefore exact. Truncation (--max-count) keeps a topo-order prefix, so
//     every node with an index below x's is still present.
//   - y in R, x == L: every intermediate node on a path y -> L reaches L and
//     cannot be reachable from L (acyclic), so it lies in R; the answer is
//     whether the DFS from y meets a node listing L as a parent. Exact unless
//     the graph was truncated and the DFS found nothing (then per-pair).
//   - x in R, y == tip: true by definition of R. x in R, y == L: false.
//   - anything else falls back to one cached `merge-base --is-ancestor`.
type ancestryOracle struct {
	ctx      context.Context
	runner   wsgit.Runner // local-only
	root     string
	tip      string // resolved full OID
	lowerRaw string

	resolved map[string]string // raw -> full OID, "" when unresolvable
	pairs    map[[2]string]bool

	graphBuilt     bool
	graphErr       error  // the graph read failed (not an unresolvable L)
	lower          string // resolved L; "" disables the graph
	nodes          map[string]ancestryNode
	lowerHasChild  bool
	graphTruncated bool

	// err is the first inspection failure (not a negative answer, not an
	// unresolvable object); callers check it after a batch of queries.
	err error
}

type ancestryNode struct {
	index   int
	parents []string
}

// newAncestryOracle resolves tipRaw once; failure is an error. lowerRaw is the
// graph's lower bound, resolved lazily on the first query.
func newAncestryOracle(ctx context.Context, runner wsgit.Runner, root, tipRaw, lowerRaw string) (*ancestryOracle, error) {
	local := localOnlyGitRunner(runner)
	tip, err := ResolveCommitLocal(ctx, local, root, tipRaw)
	if err != nil {
		return nil, fmt.Errorf("resolve review ledger tip %s: %w", tipRaw, err)
	}
	return &ancestryOracle{
		ctx:      ctx,
		runner:   local,
		root:     root,
		tip:      tip,
		lowerRaw: lowerRaw,
		resolved: map[string]string{tipRaw: tip, tip: tip},
		pairs:    map[[2]string]bool{},
	}, nil
}

// resolve maps a written SHA to its full OID, "" when it is not a local commit.
func (o *ancestryOracle) resolve(raw string) string {
	if raw == "" {
		return ""
	}
	if full, ok := o.resolved[raw]; ok {
		return full
	}
	full := ""
	if fullLowerSHARE.MatchString(raw) {
		o.ensureGraph()
		if raw == o.lower {
			full = raw
		} else if _, ok := o.nodes[raw]; ok {
			full = raw
		}
	}
	if full == "" {
		if out, err := ResolveCommitLocal(o.ctx, o.runner, o.root, raw); err == nil {
			full = out
		}
	}
	o.resolved[raw] = full
	return full
}

// ensureGraph reads R once. An unresolvable L silently disables the graph; a
// failing read records graphErr (stamp writers refuse on it) and also falls
// back to per-pair answers.
func (o *ancestryOracle) ensureGraph() {
	if o.graphBuilt {
		return
	}
	o.graphBuilt = true
	if o.lowerRaw == "" {
		return
	}
	lower, ok := o.resolved[o.lowerRaw]
	if !ok {
		if out, err := ResolveCommitLocal(o.ctx, o.runner, o.root, o.lowerRaw); err == nil {
			lower = out
		}
		o.resolved[o.lowerRaw] = lower
	}
	if lower == "" {
		return
	}
	out, err := o.runner.RunGit(o.ctx, o.root, "rev-list", "--topo-order", "--parents",
		fmt.Sprintf("--max-count=%d", ancestryGraphCap), o.tip, "^"+lower, "--")
	if err != nil {
		o.graphErr = fmt.Errorf("read review ledger commit graph %s..%s: %w", lower, o.tip, err)
		return
	}
	nodes := make(map[string]ancestryNode)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		parents := fields[1:]
		for _, p := range parents {
			if p == lower {
				o.lowerHasChild = true
			}
		}
		nodes[fields[0]] = ancestryNode{index: len(nodes), parents: parents}
	}
	o.graphTruncated = len(nodes) >= ancestryGraphCap
	o.nodes = nodes
	o.lower = lower
	o.resolved[lower] = lower
}

// isAncestor reports x <= y for resolved OIDs; "" (unresolvable) is never an
// ancestor or descendant. Inspection failures are recorded in o.err and answer
// false.
func (o *ancestryOracle) isAncestor(x, y string) bool {
	if x == "" || y == "" {
		return false
	}
	if x == y {
		return true
	}
	key := [2]string{x, y}
	if v, ok := o.pairs[key]; ok {
		return v
	}
	v, ok := o.graphAnswer(x, y)
	if !ok {
		var err error
		v, err = o.mergeBaseIsAncestor(x, y)
		if err != nil {
			if o.err == nil {
				o.err = err
			}
			return false
		}
	}
	o.pairs[key] = v
	return v
}

func (o *ancestryOracle) graphAnswer(x, y string) (answer, ok bool) {
	o.ensureGraph()
	if o.lower == "" {
		return false, false
	}
	xNode, xIn := o.nodes[x]
	_, yIn := o.nodes[y]
	switch {
	case xIn && y == o.tip:
		return true, true
	case xIn && y == o.lower:
		return false, true
	case x == o.lower && y == o.tip && (o.lowerHasChild || !o.graphTruncated):
		return o.lowerHasChild, true
	case yIn && xIn:
		return o.searchFrom(y, x, xNode.index, true), true
	case yIn && x == o.lower:
		if o.searchFrom(y, x, 0, false) {
			return true, true
		}
		if !o.graphTruncated {
			return false, true
		}
	}
	return false, false
}

// searchFrom walks parents from y within R looking for target. With prune,
// nodes whose topo index exceeds limit cannot reach target and are skipped.
func (o *ancestryOracle) searchFrom(y, target string, limit int, prune bool) bool {
	visited := map[string]bool{y: true}
	stack := []string{y}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, p := range o.nodes[n].parents {
			if p == target {
				return true
			}
			if visited[p] {
				continue
			}
			node, in := o.nodes[p]
			if !in || (prune && node.index > limit) {
				continue
			}
			visited[p] = true
			stack = append(stack, p)
		}
	}
	return false
}

// mergeBaseIsAncestor is IsAncestorLocal on already-resolved OIDs.
func (o *ancestryOracle) mergeBaseIsAncestor(x, y string) (bool, error) {
	_, err := o.runner.RunGit(o.ctx, o.root, "merge-base", "--is-ancestor", x, y)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}
