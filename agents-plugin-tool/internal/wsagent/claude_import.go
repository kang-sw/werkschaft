package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsclaudeimport"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func init() {
	wsstate.RegisterSessionImportRule(wsclaudeimport.StagingDirName, wsclaudeimport.IsImportFileName)
}

// ImportLaunch retains validated private launch options for the import bridge.
type ImportLaunch struct {
	Root, Harness, Model, Effort, Provider string
	backend                                string
	options                                LeadOptions
}

// PrepareImportLaunch validates public launch choices without creating a session.
// Its caller must have passed the trusted-write gate.
func (r *Runner) PrepareImportLaunch(raw json.RawMessage) (ImportLaunch, error) {
	l, err := r.prepareImportLaunch(raw)
	if err != nil {
		var status interface{ HTTPStatus() int }
		code := http.StatusInternalServerError
		if errors.As(err, &status) {
			code = status.HTTPStatus()
		}
		return ImportLaunch{}, &requestError{status: code, msg: err.Error()}
	}
	return l, nil
}

func (r *Runner) prepareImportLaunch(raw json.RawMessage) (ImportLaunch, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ImportLaunch{}, badRequest("%v", err)
	}
	// Map only public import-form fields into the existing HTTP request type.
	allowed := []string{"root", "harness", "provider", "model", "effort", "label", "permission_level", "permission_full_ack", "approval_strategy", "permission_mode", "whiteboard_first", "tier_bundle", "tier_bundle_tier"}
	mapped := map[string]json.RawMessage{}
	for _, name := range allowed {
		if v, ok := fields[name]; ok {
			mapped[name] = v
		}
	}
	for _, name := range []string{"approval_strategy", "permission_mode", "permission_level"} {
		if string(mapped[name]) == "\"\"" {
			delete(mapped, name)
		}
	}
	if string(mapped["permission_full_ack"]) == "false" {
		delete(mapped, "permission_full_ack")
	}
	for from, to := range map[string]string{"conversation_history": "conv_history_access", "dashboard_control": "dashboard_control_access"} {
		if v, ok := fields[from]; ok {
			mapped[to] = v
		}
	}
	if v, ok := fields["isolation"]; ok {
		var isolated bool
		if string(v) == "null" || json.Unmarshal(v, &isolated) != nil {
			return ImportLaunch{}, badRequest("isolation must be a boolean")
		}
		if isolated {
			mapped["plugin_isolation"] = json.RawMessage("\"isolated\"")
		}
	}
	if len(mapped["permission_level"]) != 0 || len(mapped["permission_full_ack"]) != 0 || len(mapped["approval_strategy"]) != 0 {
		for name, value := range mapped {
			if string(value) == "null" {
				return ImportLaunch{}, badRequest("unknown or null selection field: %s", name)
			}
		}
	}
	data, _ := json.Marshal(mapped)
	var b leadRequest
	if err := json.Unmarshal(data, &b); err != nil {
		return ImportLaunch{}, badRequest("malformed JSON body: %v", err)
	}
	tierBundle, tierBundleTier := r.validLeadTierSlot(b)
	opts := LeadOptions{TierBundle: tierBundle, TierBundleTier: tierBundleTier, Label: b.Label, Model: b.Model, Provider: b.Provider, Effort: b.Effort,
		PermissionMode: b.PermissionMode, PluginIsolation: b.PluginIsolation, WhiteboardFirst: b.WhiteboardFirst,
		ConvHistoryAccess: b.ConvHistoryAccess, DashboardControlAccess: b.DashboardControlAccess}
	if b.present() {
		level, ack, err := b.selection()
		if err != nil {
			return ImportLaunch{}, err
		}
		opts.PermissionLevel, opts.PermissionFullAck, opts.permissionUser = level, ack, true
		opts.ApprovalStrategy, err = b.approvalStrategy()
		if err != nil {
			return ImportLaunch{}, err
		}
	}
	profile, opts, err := r.prepareLeadOptions(b.Harness, opts)
	if err != nil {
		return ImportLaunch{}, err
	}
	var rp ResolvedProfile
	opts.prepareImport = &rp
	if _, err := r.create(profile, b.Root, &opts, nil); err != nil {
		return ImportLaunch{}, err
	}
	opts.prepareImport = nil
	model, effort, provider := rp.Definition.Model, rp.Definition.Effort, rp.Definition.Provider
	if opts.Model != "" {
		model = opts.Model
	}
	if opts.Effort != "" {
		effort = opts.Effort
	}
	if opts.Provider != "" {
		provider = opts.Provider
	}
	return ImportLaunch{Root: filepath.Clean(strings.TrimSpace(b.Root)), Harness: rp.Definition.Backend,
		Model: model, Effort: effort, Provider: provider, backend: strings.TrimSpace(b.Harness), options: opts}, nil
}

// ImportSummaryTarget resolves the compaction-summary tier without touching live
// rotation state. Unsupported routes fall back to the launch tuple. The
// imported lead is its own root lead, so both sides resolve bundle-first
// through its launch bundle, as its compaction will once it is created.
func (r *Runner) ImportSummaryTarget(l ImportLaunch) AcquireSpec {
	rec := Record{Root: l.Root, Backend: l.Harness, Lead: true}
	tierCtx := wsconfig.TierContext{CallerHarness: l.Harness, LeadHarness: l.Harness, CallerBundle: l.options.TierBundle, LeadBundle: l.options.TierBundle}
	target, _, ok := r.summaryTargetResolver(r.supervisorConfig(rec), tierCtx)(l.Harness, "")
	if ok {
		target.SystemPrompt = ""
		return target
	}
	return AcquireSpec{Harness: TierRuntimeHarness(l.Harness), Model: l.Model, Effort: l.Effort, Provider: l.Provider, Mode: PureOneShot}
}

// CreateImportedLead opens an idle lead with immutable files already in place
// before record persistence and publication.
func (r *Runner) CreateImportedLead(l ImportLaunch, stagingDir string) (State, error) {
	if l.backend == "" {
		return State{}, badRequest("import launch was not prepared")
	}
	if stagingDir == "" {
		return State{}, badRequest("import staging directory is required")
	}
	opts := l.options
	opts.importStagingDir = stagingDir
	return r.CreateLead(l.backend, l.Root, opts)
}

func moveImportFiles(staging, dir string) error {
	entries, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	found := false
	// Validate the whole set before moving. DirEntry.Info uses lstat.
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !wsclaudeimport.IsImportFileName(entry.Name()) {
			return fmt.Errorf("invalid staged import file %q", entry.Name())
		}
		found = found || entry.Name() == wsclaudeimport.HandoffFileName
	}
	if !found {
		return fmt.Errorf("staged import is missing %s", wsclaudeimport.HandoffFileName)
	}
	if _, err := wsclaudeimport.ReadHandoff(filepath.Join(staging, wsclaudeimport.HandoffFileName)); err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.Rename(filepath.Join(staging, entry.Name()), filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return os.Remove(staging)
}

func (r *Runner) rollbackImportedLead(id, dir string) error {
	var err error
	if r.rollbackLeadLabel != nil {
		err = errors.Join(err, r.rollbackLeadLabel(id))
	}
	r.perms.Delete(id)
	permissionSelections.Delete(dir)
	r.recordBaseMu.Lock()
	delete(r.recordBase, id)
	r.recordBaseMu.Unlock()
	r.hiredByReqMu.Lock()
	for request, replyID := range r.hiredByReq {
		if replyID == id {
			delete(r.hiredByReq, request)
		}
	}
	r.hiredByReqMu.Unlock()
	if r.meta != nil {
		err = errors.Join(err, r.meta.DeleteSession(context.Background(), id))
	} else if r.durableRecords != nil {
		err = errors.Join(err, r.durableRecords.DeleteDurableAgentRecord(context.Background(), id))
	}
	return errors.Join(err, os.RemoveAll(dir))
}

type importHandoffCache struct {
	importHandoffLoaded bool
	importHandoff       *wsclaudeimport.ImportHandoff
}

// Cache presence and absence on the conversation loop: restarts and compactions
// perform no additional handoff reads.
func (c *conv) importHandoffInstructions(nativeReadsRemoved bool) string {
	if !c.importHandoffLoaded {
		c.importHandoffLoaded = true
		h, err := wsclaudeimport.ReadHandoff(filepath.Join(c.dir, wsclaudeimport.HandoffFileName))
		if err == nil {
			c.importHandoff = &h
		} else if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(c.r.opts.Log, "agent %s: skip import handoff: %v\n", c.rec.ReplyID, err)
		}
	}
	if c.importHandoff == nil {
		return ""
	}
	route := wsclaudeimport.ReadRouteNative
	if c.r.lifecycle(c.rec.Backend).ExecReadTools || nativeReadsRemoved {
		route = wsclaudeimport.ReadRouteDirectFS
	} else if c.rec.Backend == BackendAgy {
		route = wsclaudeimport.ReadRouteCodeModeFS
	}
	return wsclaudeimport.RenderInstructions(*c.importHandoff, c.dir, route)
}
