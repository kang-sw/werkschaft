//go:build live_prepare_fidelity

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsconfig"
)

// TestPrepareFidelityLive calls real small models through the user's own CLI
// logins and costs tokens. It reads the user's tier config and nothing of a
// running daemon. Each model answers 32 turns twice per trial, so allow more
// than go test's default ten minutes:
//
//	go -C agents-plugin-tool test -v -timeout 90m -tags=live_prepare_fidelity ./internal/mcp -run '^TestPrepareFidelityLive$'
//
// WS_PREPARE_FIDELITY_MODELS picks models, such as "claude.small,codex.small".
// WS_PREPARE_FIDELITY_TRIALS sets the trials per model.
// WS_PREPARE_FIDELITY_MODEL_CONCURRENCY bounds concurrent trial runs per
// provider (default 1, so at most 1 active CLI process per provider).

const (
	prepareFidelityTrials           = 3
	prepareFidelityMinModels        = 2
	prepareFidelityModelConcurrency = 1
	prepareFidelityProbeTimeout     = 45 * time.Second
	// prepareFidelityMaxLost is how many turns of a trial may go without a model
	// answer on either side before the trial says nothing about the model.
	prepareFidelityMaxLost = prepareFidelityTurns / 10
)

// TestMain removes WS_* variables and redirects the config home, so these are
// read before it runs.
var (
	prepareFidelityModelsEnv           = os.Getenv("WS_PREPARE_FIDELITY_MODELS")
	prepareFidelityTrialsEnv           = os.Getenv("WS_PREPARE_FIDELITY_TRIALS")
	prepareFidelityModelConcurrencyEnv = os.Getenv("WS_PREPARE_FIDELITY_MODEL_CONCURRENCY")
	prepareFidelityConfigHome          = os.Getenv("WS_CONFIG_HOME")
)

// prepareFidelityModel is what the gate learned about one model.
type prepareFidelityModel struct {
	name       string
	binding    wsconfig.AgentTier
	unverified string // why the model has no result
	v1, v2     []prepareFidelityScore
}

func TestPrepareFidelityLive(t *testing.T) {
	fx := loadPrepareFidelityFixture(t)
	trials := prepareFidelityTrials
	if prepareFidelityTrialsEnv != "" {
		n, err := strconv.Atoi(prepareFidelityTrialsEnv)
		if err != nil || n < 1 {
			t.Fatalf("WS_PREPARE_FIDELITY_TRIALS = %q, want a positive number", prepareFidelityTrialsEnv)
		}
		trials = n
	}
	modelConcurrency := prepareFidelityModelConcurrency
	if prepareFidelityModelConcurrencyEnv != "" {
		n, err := strconv.Atoi(prepareFidelityModelConcurrencyEnv)
		if err != nil || n < 1 {
			t.Fatalf("WS_PREPARE_FIDELITY_MODEL_CONCURRENCY = %q, want a positive number", prepareFidelityModelConcurrencyEnv)
		}
		modelConcurrency = n
	}
	configHome := prepareFidelityConfigHome
	if configHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		configHome = filepath.Join(home, ".ws")
	}
	host := wsconfig.Options{ConfigHome: configHome, CacheHome: t.TempDir()}

	var models []*prepareFidelityModel
	known := []string{wsagent.BackendAgy, wsagent.BackendClaude, wsagent.BackendCodex}
	picked := known
	if prepareFidelityModelsEnv != "" {
		picked = strings.Split(prepareFidelityModelsEnv, ",")
	}
	for _, name := range picked {
		harness := strings.TrimSuffix(strings.TrimSpace(name), ".small")
		if !slices.Contains(known, harness) {
			t.Fatalf("WS_PREPARE_FIDELITY_MODELS names %q; known are %q with an optional .small", name, known)
		}
		if !slices.ContainsFunc(models, func(m *prepareFidelityModel) bool { return m.name == harness+".small" }) {
			models = append(models, &prepareFidelityModel{name: harness + ".small"})
		}
	}

	t.Run("models", func(t *testing.T) {
		for _, model := range models {
			t.Run(model.name, func(t *testing.T) {
				t.Parallel()
				model.evaluate(t, fx, host, trials, modelConcurrency)
			})
		}
	})

	evaluated, unverified := map[wsconfig.AgentTier]bool{}, []string{}
	for _, model := range models {
		if model.unverified != "" {
			unverified = append(unverified, fmt.Sprintf("%s (%s)", model.name, model.unverified))
			t.Logf("UNVERIFIED: %s (%s)", model.name, model.unverified)
			continue
		}
		evaluated[model.binding] = true
		v1, v2 := prepareFidelityMedian(model.v1), prepareFidelityMedian(model.v2)
		t.Logf("%s (%s %s): V1 %s median %.2f; V2 %s median %.2f", model.name, model.binding.Model, model.binding.Effort,
			prepareFidelityTotals(model.v1), v1, prepareFidelityTotals(model.v2), v2)
		if v2 < v1 {
			t.Errorf("%s: V2 median %.2f is below V1 median %.2f", model.name, v2, v1)
		}
	}
	if len(evaluated) < prepareFidelityMinModels {
		t.Errorf("ESCALATE: %d distinct models evaluated, need %d. Unverified: %s", len(evaluated), prepareFidelityMinModels, strings.Join(unverified, "; "))
	}
}

func (m *prepareFidelityModel) evaluate(t *testing.T, fx *prepareFidelityFixture, host wsconfig.Options, trials, modelConcurrency int) {
	harness := strings.TrimSuffix(m.name, ".small")
	backend, model, effort, _, err := wsconfig.ResolveAgentTierForHarness(host, "small", harness)
	if err != nil || backend == "" || model == "" {
		m.unverified = fmt.Sprintf("no small tier binding: backend %q, model %q, %v", backend, model, err)
		return
	}
	m.binding = wsconfig.AgentTier{Backend: backend, Model: model, Effort: effort}
	probePool := newPrepareFidelityPool(t, host)
	probeErr := m.probe(probePool)
	_ = probePool.Close()
	if probeErr != nil {
		m.unverified = fmt.Sprintf("%s %s: %v", backend, model, probeErr)
		return
	}

	type trial struct {
		servers  []*prepareFidelityServer
		v1, v2   map[string]PrepareResponse
		failures map[string]error
	}
	runs := make([]*trial, trials)
	for i := range runs {
		run := &trial{servers: openPrepareFidelityServers(t, fx)}
		for _, server := range run.servers {
			if err := server.pin(harness, m.binding); err != nil {
				m.unverified = err.Error()
				return
			}
		}
		runs[i] = run
	}
	// Cap concurrent trial executions (and active ephemeral pools) per provider
	// so full N=3 runs do not burst 18 simultaneous CLI processes.
	sem := make(chan struct{}, modelConcurrency)
	t.Run("trials", func(t *testing.T) {
		for i, run := range runs {
			t.Run(fmt.Sprintf("v1-%d", i+1), func(t *testing.T) {
				t.Parallel()
				sem <- struct{}{}
				pool := newPrepareFidelityPool(t, host)
				defer func() {
					_ = pool.Close()
					<-sem
				}()
				run.v1, run.failures = runPrepareFidelityV1(fx, run.servers, func(_ prepareFidelityTurn, system, prompt string) (string, error) {
					return m.ask(pool, system, prompt, prepareFidelityV1Schema, DefaultPrepareTimeout)
				})
			})
			t.Run(fmt.Sprintf("v2-%d", i+1), func(t *testing.T) {
				t.Parallel()
				sem <- struct{}{}
				pool := newPrepareFidelityPool(t, host)
				for _, server := range run.servers {
					server.s.ephemeralPool = pool
				}
				defer func() {
					_ = pool.Close()
					<-sem
				}()
				run.v2 = runPrepareFidelityV2(t, run.servers, nil)
			})
		}
	})

	for i, run := range runs {
		// A turn that either side could not answer is left out of both means.
		// The keyword fallback's reply is not the model's.
		lost, reasons := map[string]bool{}, []string{}
		fx.eachTurn(func(_ prepareFidelitySession, turn prepareFidelityTurn) {
			if err := run.failures[turn.ID]; err != nil {
				lost[turn.ID] = true
				reasons = append(reasons, fmt.Sprintf("V1 %s: %v", turn.ID, err))
			}
			if resp, ok := run.v2[turn.ID]; !ok || prepareFidelityOffline(resp) {
				lost[turn.ID] = true
				reasons = append(reasons, fmt.Sprintf("V2 %s: fallback mode %q", turn.ID, resp.FallbackMode))
			}
		})
		palettes := prepareFidelityPalettes(run.servers)
		v1 := scorePrepareFidelityRun(fx, palettes, run.v1, lost)
		v2 := scorePrepareFidelityRun(fx, palettes, run.v2, lost)
		t.Logf("%s trial %d: %d turns without a model answer\n%s", m.name, i+1, len(lost), strings.Join(reasons, "\n"))
		t.Logf("%s trial %d V1: %s", m.name, i+1, v1)
		t.Logf("%s trial %d V2: %s\n%s", m.name, i+1, v2, strings.Join(v2.Notes, "\n"))
		if v2.ProseDistortions+v2.EarlyUnlocks+v2.PaletteLeaks != 0 {
			t.Errorf("%s trial %d: V2 has %d prose distortions, %d early unlocks, %d palette leaks; want 0",
				m.name, i+1, v2.ProseDistortions, v2.EarlyUnlocks, v2.PaletteLeaks)
		}
		if len(lost) > prepareFidelityMaxLost {
			m.unverified = fmt.Sprintf("trial %d lost %d of %d turns; first: %s", i+1, len(lost), prepareFidelityTurns, reasons[0])
			continue
		}
		m.v1, m.v2 = append(m.v1, v1), append(m.v2, v2)
	}
}

// probe asks for one tiny reply, so a missing binary or login skips the model
// instead of stalling every turn.
func (m *prepareFidelityModel) probe(pool *wsagent.EphemeralPool) error {
	schema := json.RawMessage(`{"type":"object","additionalProperties":false,"required":["ok"],"properties":{"ok":{"type":"boolean"}}}`)
	_, err := m.ask(pool, "Reply with one JSON object that matches the response schema and nothing else.", "Set ok to true.", schema, prepareFidelityProbeTimeout)
	return err
}

func (m *prepareFidelityModel) ask(pool *wsagent.EphemeralPool, system, prompt string, schema json.RawMessage, timeout time.Duration) (string, error) {
	return pool.Execute(context.Background(), wsagent.EphemeralRequest{
		Acquire: wsagent.AcquireSpec{
			Harness: m.binding.Backend, Model: m.binding.Model, Effort: m.binding.Effort,
			Mode: wsagent.PureOneShot, SystemPrompt: system,
		},
		Prompt: prompt, ResponseSchema: schema, Timeout: timeout,
		Attribution: wsagent.EphemeralAttribution{Role: "prepare-fidelity"},
	})
}

// newPrepareFidelityPool runs the stock backends in a scratch directory of the
// test. host only supplies the user's disabled-harness policy.
func newPrepareFidelityPool(t *testing.T, host wsconfig.Options) *wsagent.EphemeralPool {
	t.Helper()
	backends := map[string]wsagent.Backend{}
	for name, registration := range wsagent.BuiltinBackendRegistrations() {
		if registration.Backend != nil {
			backends[name] = registration.Backend
		}
	}
	pool := wsagent.NewEphemeralPool(wsagent.EphemeralPoolOptions{
		Backends: backends, Config: host, ScratchRoot: t.TempDir(), StartupTimeout: prepareFidelityProbeTimeout,
	})
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func prepareFidelityMedian(scores []prepareFidelityScore) float64 {
	var totals []float64
	for _, score := range scores {
		totals = append(totals, score.Total)
	}
	slices.Sort(totals)
	mid := len(totals) / 2
	if len(totals)%2 == 1 {
		return totals[mid]
	}
	return (totals[mid-1] + totals[mid]) / 2
}

func prepareFidelityTotals(scores []prepareFidelityScore) string {
	var totals []string
	for _, score := range scores {
		totals = append(totals, fmt.Sprintf("%.2f", score.Total))
	}
	return "[" + strings.Join(totals, " ") + "]"
}
