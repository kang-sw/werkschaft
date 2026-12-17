package wsrationale

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

var fullCommitOID = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// One thread can span the whole scan. Bound each no-walk argv independently
// of the thread limit (under 7 KiB of hashes even for SHA-256).
const ticketTouchBatchSize = 100

// Only retain evidence for stems mentioned by each surviving commit.
func projectedStemOrder(ctx context.Context, runner wsgit.Runner, root string, commits []rawCommit, candidates []Record) (map[string][]string, error) {
	touches := map[string]map[string]bool{}
	var hashes []string
	for i, rec := range candidates {
		if i%ctxCheckStride == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(rec.Stems) < 2 || touches[rec.Hash] != nil {
			continue
		}
		if !fullCommitOID.MatchString(rec.Hash) {
			return nil, fmt.Errorf("invalid commit hash in ticket touch lookup")
		}
		hashes = append(hashes, rec.Hash)
		mentioned := make(map[string]bool, len(rec.Stems))
		for _, stem := range rec.Stems {
			mentioned[stem] = false
		}
		touches[rec.Hash] = mentioned
	}
	if len(hashes) == 0 {
		return nil, nil
	}
	for batch := range slices.Chunk(hashes, ticketTouchBatchSize) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := readTicketTouches(ctx, runner, root, batch, touches); err != nil {
			return nil, fmt.Errorf("lookup ticket touches: %w", err)
		}
	}

	// Reconstruct first-mention order from the original body. The projected
	// records may already have promoted a different touched ticket or update.
	resolved := make(map[string][]string, len(hashes))
	for i, c := range commits {
		if i%ctxCheckStride == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if touched := touches[c.hash]; touched != nil {
			body := stripTrailerBlock(c.body)
			resolved[c.hash] = prioritizeStems(extractStems(body), body, touched)
		}
	}
	return resolved, nil
}

// Use the normal scan's full diff so Git treats renames identically and
// emits a header even when the commit changed no ticket. Git quotes control
// bytes in --name-only paths, so recSep starts only a commit header.
func readTicketTouches(ctx context.Context, runner wsgit.Runner, root string, hashes []string, touches map[string]map[string]bool) error {
	args := []string{"log", "--no-walk=unsorted", "--diff-merges=first-parent", "--name-only", "--format=" + recSep + "%H"}
	args = append(args, hashes...)
	args = append(args, "--")
	consume := func(rd io.Reader) error {
		scanner := bufio.NewScanner(rd)
		var current map[string]bool
		next := 0
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			line := scanner.Text()
			if hash, ok := strings.CutPrefix(line, recSep); ok {
				if next >= len(hashes) || hash != hashes[next] {
					return fmt.Errorf("unexpected commit in git log")
				}
				current = touches[hash]
				next++
			} else if stem := ticketDocStem(strings.TrimSpace(line)); stem != "" {
				if _, mentioned := current[stem]; mentioned {
					current[stem] = true
				}
			}
		}
		if err := scanner.Err(); err != nil {
			return err
		}
		if next != len(hashes) {
			return fmt.Errorf("missing commit %s in git log", hashes[next])
		}
		return nil
	}
	if sr, ok := runner.(wsgit.StreamRunner); ok {
		return sr.StreamGit(ctx, root, consume, args...)
	}
	out, err := runner.RunGit(ctx, root, args...)
	if err != nil {
		return err
	}
	return consume(bytes.NewReader(out))
}
