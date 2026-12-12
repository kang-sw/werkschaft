package wsagent

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

var _ wsdashboard.AgentInstructionHost = (*Runner)(nil)

// AppliedInstructions identifies the destination and the effective text at
// setup. Exactly one of HolderID and DaemonNonce identifies the recipient.
// Raw instructions stay out of the agent record.
type AppliedInstructions struct {
	Harness     string `json:"harness"`
	Model       string `json:"model"`
	HolderID    string `json:"holder_id,omitempty"`
	DaemonNonce string `json:"daemon_nonce,omitempty"`
	HarnessHash string `json:"harness_hash"`
	ModelHash   string `json:"model_hash"`
}

func newInstructionNonce() string {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "" // Without entropy, holderless evidence must stay unknown.
	}
	return hex.EncodeToString(nonce[:])
}

type instructionLevel struct {
	text string
	hash string
}

func fingerprintInstruction(text string) instructionLevel {
	sum := sha256.Sum256([]byte(text))
	return instructionLevel{text: text, hash: hex.EncodeToString(sum[:])}
}

var emptyInstruction = fingerprintInstruction("")

type instructionRow struct {
	harness instructionLevel
	models  map[string]instructionLevel
}

type instructionSnapshot struct {
	rows map[string]instructionRow
}

// Called during construction and under globalReloadMu thereafter. Valid
// distinguishes an unreadable config or malformed row from an empty level.
// Publish even on error so old settings cannot appear current.
func (r *Runner) reloadHarnessInstructions() {
	view, _ := wsconfig.LoadHarnessInstructions(r.opts.Config)
	rows := make(map[string]instructionRow, len(r.opts.Backends))
	for name := range r.opts.Backends {
		if name == "" || !view.Valid(name) {
			continue
		}
		base, _ := view.Resolve(name, "")
		row := instructionRow{harness: fingerprintInstruction(base)}
		for model := range view.Models(name) {
			_, text := view.Resolve(name, model)
			if text == "" {
				continue // Disabled and unknown models share the empty digest.
			}
			if row.models == nil {
				row.models = make(map[string]instructionLevel)
			}
			row.models[model] = fingerprintInstruction(text)
		}
		rows[name] = row
	}
	r.instructions.Store(&instructionSnapshot{rows: rows})
}

func (r *Runner) instructionLevels(harness, model string) (instructionLevel, instructionLevel, bool) {
	snapshot := r.instructions.Load()
	if snapshot == nil {
		return instructionLevel{}, instructionLevel{}, false
	}
	row, ok := snapshot.rows[harness]
	extra, found := row.models[model]
	if !found {
		extra = emptyInstruction
	}
	return row.harness, extra, ok
}

// Keep the unbound stamp with the parts used for composition. A settings
// edit while the process starts must leave that setup's evidence intact.
type instructionSetup struct {
	harnessText, modelText string
	stamp                  *AppliedInstructions
}

func (r *Runner) instructionSetup(harness, model string) instructionSetup {
	base, extra, ok := r.instructionLevels(harness, model)
	if !ok {
		return instructionSetup{}
	}
	return instructionSetup{
		harnessText: base.text, modelText: extra.text,
		stamp: &AppliedInstructions{
			Harness: harness, Model: model,
			HarnessHash: base.hash, ModelHash: extra.hash,
		},
	}
}

// bindInstructions binds a confirmed setup or a trusted stamp carried by a
// resume that retains the original instructions. Never mutate a shared stamp.
func (r *Runner) bindInstructions(stamp *AppliedInstructions, holderID string) *AppliedInstructions {
	if stamp == nil {
		return nil
	}
	bound := *stamp
	bound.HolderID, bound.DaemonNonce = holderID, ""
	if holderID == "" {
		if r.daemonNonce == "" {
			return nil
		}
		bound.DaemonNonce = r.daemonNonce
	}
	return &bound
}

func validInstructionHash(hash string) bool {
	if len(hash) != sha256.Size*2 {
		return false
	}
	var digest [sha256.Size]byte
	_, err := hex.Decode(digest[:], []byte(hash))
	return err == nil
}

// trustedInstructions checks the original recipient before any rebind.
// A model change in place preserves the identity of the process.
func (r *Runner) trustedInstructions(rec Record) *AppliedInstructions {
	stamp := rec.AppliedInstructions
	if stamp == nil || rec.Backend == "" || stamp.Harness != rec.Backend || stamp.HolderID != rec.HolderID {
		return nil
	}
	if rec.HolderID == "" {
		if r.daemonNonce == "" || stamp.DaemonNonce != r.daemonNonce {
			return nil
		}
	} else if stamp.DaemonNonce != "" {
		return nil
	}
	if !validInstructionHash(stamp.HarnessHash) || !validInstructionHash(stamp.ModelHash) {
		return nil
	}
	return stamp
}

// InstructionStatus compares fingerprints for the live destination only.
// The dashboard reads this on every refresh, including between turns.
func (r *Runner) InstructionStatus(replyID string) wsdashboard.InstructionStatus {
	if r == nil || replyID == "" {
		return ""
	}
	c := r.resident(replyID)
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.parkedOut || c.proc == nil {
		return ""
	}
	stamp := r.trustedInstructions(c.rec)
	if stamp == nil {
		return wsdashboard.InstructionsUnknown
	}
	base, extra, ok := r.instructionLevels(c.rec.Backend, c.rec.Model)
	if !ok {
		return wsdashboard.InstructionsUnknown
	}
	harnessChanged := !strings.EqualFold(stamp.HarnessHash, base.hash)
	modelChanged := !strings.EqualFold(stamp.ModelHash, extra.hash)
	switch {
	case harnessChanged && modelChanged:
		return wsdashboard.InstructionsPendingBoth
	case harnessChanged:
		return wsdashboard.InstructionsPendingHarness
	case modelChanged:
		return wsdashboard.InstructionsPendingModel
	default:
		return wsdashboard.InstructionsCurrent
	}
}
