package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsexec"
)

func (b AgyBackend) sessionChoices() ([]ModelChoice, []string) {
	return agySessionChoicesForHome(b.choicesSlotHome())
}

type agyChoiceEntry struct {
	models  []ModelChoice
	efforts []string
}

func agySessionChoicesForHome(home string) ([]ModelChoice, []string) {
	agyChoices.mu.Lock()
	defer agyChoices.mu.Unlock()
	entry := agyChoiceEntry{models: agyChoices.models, efforts: agyChoices.efforts}
	if home = normalizeAgySlotHome(home); home != "" {
		entry = agyChoices.byHome[home]
	}
	if len(entry.efforts) == 0 {
		entry.efforts = agyEfforts
	}
	return slices.Clone(entry.models), slices.Clone(entry.efforts)
}

func (b AgyBackend) hostedChoices(ctx context.Context) ([]ModelChoice, []string, error) {
	home := b.choicesSlotHome()
	models, efforts := agySessionChoicesForHome(home)
	if len(models) > 0 {
		return models, efforts, nil
	}
	command, pre, resolvedBinary, err := registeredHarnessCommand(b.Command, "agy")
	if err != nil {
		return nil, efforts, fmt.Errorf("agy models: %w", err)
	}
	args := append(slices.Clone(pre), "models")
	env := agyListingEnv(agyEnv(StartSpec{Env: environ(), AccountConfigDir: home}), home)
	out, err := runListing(ctx, command, args, harnessBinaryEnvironment(env, resolvedBinary))
	// A session may have reported while the listing was running, even if
	// that listing failed. Its report wins without waiting out a cache TTL.
	if reported, levels := agySessionChoicesForHome(home); len(reported) > 0 {
		return reported, levels, nil
	}
	if err != nil {
		return nil, efforts, fmt.Errorf("agy models: %w", err)
	}
	// A clean exit with no model (agy signed out, say) is a failure, so it
	// takes the short failure TTL and shows, not a cached empty success.
	models = parseAgyModels(out)
	if len(models) == 0 {
		return nil, efforts, errors.New("agy models: the listing named no model; is agy signed in?")
	}
	return models, efforts, nil
}

func parseAgyModels(out []byte) []ModelChoice {
	var models []ModelChoice
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		id, _, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok { // progress and other non-table lines
			continue
		}
		base, _ := agyBaseModel(strings.TrimSpace(id))
		if seen[base] || !modelPattern.MatchString(base) {
			continue
		}
		seen[base] = true
		models = append(models, ModelChoice{ID: base})
	}
	return models
}

// runListing runs a harness's model listing and returns its stdout; a test
// replaces it with a fixture.
var runListing = func(ctx context.Context, command string, args []string, env []string) ([]byte, error) {
	cmd := wsexec.HideWindow(exec.CommandContext(ctx, command, args...))
	cmd.Env = env
	// A grandchild that inherited stdout (a Windows launcher shim's) must
	// not hold the listing, and Support's choicesMu, past ctx's timeout.
	cmd.WaitDelay = time.Second
	return cmd.Output()
}

// clearAgySessionChoices expires reports when the selected executable changes.
func clearAgySessionChoices() {
	agyChoices.mu.Lock()
	defer agyChoices.mu.Unlock()
	agyChoices.models = nil
	agyChoices.efforts = nil
	clear(agyChoices.byHome)
}

// clearAgyChoicesForHome expires only the account being refreshed.
func clearAgyChoicesForHome(home string) {
	agyChoices.mu.Lock()
	defer agyChoices.mu.Unlock()
	if home = normalizeAgySlotHome(home); home == "" {
		agyChoices.models, agyChoices.efforts = nil, nil
	} else {
		delete(agyChoices.byHome, home)
	}
}
