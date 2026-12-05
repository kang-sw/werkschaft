package wsledger

import (
	"context"
	"fmt"
	"slices"
)

func (g *gitRepo) readAttachPatches(ctx context.Context, wanted map[string]string) (map[string]*attachCommit, error) {
	result := make(map[string]*attachCommit, len(wanted))
	for batch := range slices.Chunk(sortedKeys(wanted), historyBatchSize) {
		n := nonce()
		args := []string{"-c", "log.showRoot=true", "-c", "core.quotePath=true", "log",
			"--first-parent", "--no-show-signature", "--no-decorate", "--raw", "--no-abbrev",
			"--no-renames", "--no-color", "--format=%x00" + n + " %H %P", "--no-walk=unsorted"}
		args = append(append(args, batch...), "--")
		out, err := g.run(ctx, args...)
		if err != nil {
			return nil, fmt.Errorf("ledger: read attachment history including %s: %w", wanted[batch[0]], err)
		}
		for _, c := range parseAttachLog(out, n) {
			result[c.OID] = c
		}
	}
	return result, nil
}
