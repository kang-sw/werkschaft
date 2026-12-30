package wsdashboard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// CompanionStudioStdClip describes one embedded std clip template.
type CompanionStudioStdClip struct {
	Ref      string  `json:"ref"`
	Group    string  `json:"group"`
	Name     string  `json:"name"`
	Key      string  `json:"key"`
	Duration float64 `json:"duration_s"`
	Loop     bool    `json:"loop"`
	Mask     string  `json:"mask,omitempty"`
	Steps    int     `json:"steps"`
	Bytes    int     `json:"bytes"`
}

// CompanionStudioUnpackResult reports one studio.unpack copy.
type CompanionStudioUnpackResult struct {
	Warnings    []string `json:"warnings,omitempty"`
	Ref         string   `json:"ref"`
	Key         string   `json:"key"`
	Path        string   `json:"path"`
	Overwritten bool     `json:"overwritten"`
	PackRev     string   `json:"pack_rev"`
}

// CompanionStudioSelection is the last browser-reported Studio selection.
type CompanionStudioSelection struct {
	companionStudioAwareness
	SelectedAt       float64                `json:"selected_at_s"`
	SelectionState   string                 `json:"selection_state"`
	ClipKey          string                 `json:"clip_key"`
	ClipPath         string                 `json:"clip_path"`
	SourceKind       string                 `json:"source_kind"`
	Playhead         float64                `json:"playhead_s"`
	Playing          bool                   `json:"playing"`
	Duration         float64                `json:"duration_s"`
	SelectedCue      int                    `json:"selected_cue_index"`
	SelectedTarget   string                 `json:"selected_target"`
	Tweaks           []companionStudioTweak `json:"recent_user_tweaks"`
	ValidationErrors []string               `json:"validation_errors"`
	Revision         int64                  `json:"revision"`
	UpdatedAt        string                 `json:"updated_at,omitempty"`
}

// CompanionStudioInspect is the read-only studio.inspect snapshot. It is built
// from memory only: the published pack snapshot and the browser's last report.
type CompanionStudioInspect struct {
	LastCapture        *CompanionStudioCaptureMetadata `json:"last_capture,omitempty"`
	PackID             string                          `json:"pack_id"`
	PackDir            string                          `json:"pack_dir"`
	PackRev            string                          `json:"pack_rev"`
	InheritedClips     []string                        `json:"inherited_clips_v2"`
	StateMachineSource string                          `json:"state_machine_source"`
	LocalClips         []string                        `json:"local_clips_v2"`
	CatalogActions     []string                        `json:"catalog_v2_actions"`
	ClipCatalog        bool                            `json:"pack_json_clip_catalog"`
	StateMachineJS     bool                            `json:"state_machine_js"`
	BrowserConnected   bool                            `json:"browser_connected"`
	Selection          CompanionStudioSelection        `json:"selection"`
	VRM                *companionStudioVRM             `json:"vrm"`
	Warnings           []string                        `json:"warnings,omitempty"`
	FileErrors         []string                        `json:"file_validation_errors"`
}

// CompanionStudioPreviewCommand is one bounded live-preview request. The
// envelope leaves room for later actions (for example a state-machine event).
type CompanionStudioPreviewCommand struct {
	Action  string   `json:"action"`
	ClipKey string   `json:"clip_key,omitempty"`
	StdRef  string   `json:"std_ref,omitempty"`
	TimeSec *float64 `json:"time_sec,omitempty"`
}

// CompanionStudioPreviewResult reports delivery of a preview command.
type CompanionStudioPreviewResult struct {
	Connected bool                      `json:"connected"`
	Acked     bool                      `json:"acked"`
	CommandID string                    `json:"command_id,omitempty"`
	Note      string                    `json:"note,omitempty"`
	Selection *CompanionStudioSelection `json:"selection,omitempty"`
}

// companionStudioPreviewWait bounds how long studio.preview waits for an ack.
var companionStudioPreviewWait = 3 * time.Second

// CompanionStudioStdList lists embedded std templates in deterministic order.
func (d *Daemon) CompanionStudioStdList() []CompanionStudioStdClip {
	std := companionClipV2Std()
	refs := sortedCompanionKeys(std)
	companionStudioStdOrder(refs)
	out := make([]CompanionStudioStdClip, 0, len(refs))
	for _, ref := range refs {
		data := std[ref]
		group, name, _ := strings.Cut(strings.TrimPrefix(ref, "std:"), "/")
		var doc struct {
			Key   string
			Mask  string
			Steps []json.RawMessage
		}
		_ = json.Unmarshal(data, &doc)
		var entry struct {
			Duration float64 `json:"duration_s"`
			Loop     bool    `json:"loop"`
		}
		_ = json.Unmarshal(companionStudioEntry(doc.Key, data), &entry)
		out = append(out, CompanionStudioStdClip{
			Ref: ref, Group: group, Name: name, Key: doc.Key, Duration: entry.Duration, Loop: entry.Loop,
			Mask: doc.Mask, Steps: len(doc.Steps), Bytes: len(data),
		})
	}
	return out
}

// CompanionStudioStdRead returns one embedded std clip verbatim.
func (d *Daemon) CompanionStudioStdRead(ref string) ([]byte, error) {
	if !clipV2StdRef.MatchString(ref) {
		return nil, errors.New("ref must look like std:<group>/<name>; see studio.std_list")
	}
	data, ok := companionClipV2Std()[ref]
	if !ok {
		return nil, errors.New("unknown std clip ref " + ref + "; see studio.std_list")
	}
	return data, nil
}

func (d *Daemon) companionStudioBinding(replyID string) (CompanionStudioSession, companionStudioContext, map[string]string, error) {
	state := &d.companionStudio
	state.mu.Lock()
	defer state.mu.Unlock()
	b := state.byReply[replyID]
	if b == nil {
		return CompanionStudioSession{}, companionStudioContext{}, nil, errors.New("Studio session is not bound to a pack; open the pack in Rig Studio")
	}
	validation := map[string]string{}
	for k, v := range b.validation {
		validation[k] = v
	}
	return b.session, b.context, validation, nil
}

func (d *Daemon) companionStudioPack(id string) (*companionPack, error) {
	var pack *companionPack
	if snapshot := d.companionPacks.active.Load(); snapshot != nil {
		pack = snapshot.byID[id]
	}
	if err := companionStudioAuthorable(pack); err != nil {
		return nil, err
	}
	return pack, nil
}

// CompanionStudioUnpack copies one std template into the bound pack only.
func (d *Daemon) CompanionStudioUnpack(replyID, ref, targetKey, sentinel string, overwrite bool) (CompanionStudioUnpackResult, error) {
	session, _, _, err := d.companionStudioBinding(replyID)
	if err != nil {
		return CompanionStudioUnpackResult{}, err
	}
	targetKey = strings.TrimSpace(targetKey)
	sentinel = strings.TrimSpace(sentinel)
	if sentinel != "" {
		if targetKey != "" {
			return CompanionStudioUnpackResult{}, errors.New("target_key cannot be combined with sentinel")
		}
		if !companionSentinelSeedValid(sentinel, ref) {
			return CompanionStudioUnpackResult{}, errors.New(companionSentinelSeedError)
		}
		targetKey = sentinel
	}
	data, err := d.CompanionStudioStdRead(ref)
	if err != nil {
		return CompanionStudioUnpackResult{}, err
	}
	if sentinel == "" && targetKey != "" && !validCompanionClipKey(targetKey) {
		return CompanionStudioUnpackResult{}, errors.New("target_key must be a plain lowercase clip key")
	}
	pack, err := d.companionStudioPack(session.PackID)
	if err != nil {
		return CompanionStudioUnpackResult{}, err
	}
	want := targetKey
	if want == "" {
		var doc struct{ Key string }
		_ = json.Unmarshal(data, &doc)
		want = doc.Key
	}
	existed := pack.catalog != nil && pack.catalog.v2.owns(want)
	key, reason, gone, warnings := d.companionStudioUnpackRefAs(session.PackID, ref, targetKey, overwrite, map[string]bool{}, sentinel != "")
	switch {
	case gone:
		return CompanionStudioUnpackResult{}, errors.New("pack disappeared during unpack")
	case reason != "":
		if reason == companionUnpackExistsReason {
			return CompanionStudioUnpackResult{}, errors.New("clips-v2/" + key + ".clip2.json already exists; pass overwrite:true or choose another target_key")
		}
		return CompanionStudioUnpackResult{}, errors.New(reason)
	}
	result := CompanionStudioUnpackResult{Ref: ref, Key: key, Path: companionClipV2File(key), Overwritten: existed, Warnings: warnings}
	if pack, err := d.companionStudioPack(session.PackID); err == nil {
		result.PackRev = pack.info.Rev
	}
	return result, nil
}

func companionStudioSelectionOf(c companionStudioContext) CompanionStudioSelection {
	sel := CompanionStudioSelection{
		companionStudioAwareness: c.companionStudioAwareness, SelectedAt: c.SelectedAt,
		SelectionState: c.SelectionState, ClipKey: c.ClipKey, ClipPath: c.ClipPath, SourceKind: c.SourceKind,
		Playhead: c.Playhead, Playing: c.Playing, Duration: c.Duration, SelectedCue: c.SelectedCue,
		SelectedTarget: c.SelectedTarget, Tweaks: c.Tweaks, ValidationErrors: c.ValidationErrors, Revision: c.Revision,
	}
	if sel.SelectionState == "" {
		sel.SelectionState = "none"
	}
	if !c.UpdatedAt.IsZero() {
		sel.UpdatedAt = c.UpdatedAt.UTC().Format(time.RFC3339)
	}
	if sel.Tweaks == nil {
		sel.Tweaks = []companionStudioTweak{}
	}
	if sel.ValidationErrors == nil {
		sel.ValidationErrors = []string{}
	}
	return sel
}

func (d *Daemon) companionStudioClients(id string) int {
	h := d.companionStudioHub(id)
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clients
}

// CompanionStudioInspect snapshots the bound pack and live Studio state.
func (d *Daemon) CompanionStudioInspect(replyID string) (CompanionStudioInspect, error) {
	session, ctx, validation, err := d.companionStudioBinding(replyID)
	if err != nil {
		return CompanionStudioInspect{}, err
	}
	pack, err := d.companionStudioPack(session.PackID)
	if err != nil {
		return CompanionStudioInspect{}, err
	}
	out := CompanionStudioInspect{
		LastCapture:    d.companionStudioLastCapture(replyID),
		InheritedClips: companionStudioInheritedClips(pack), StateMachineSource: companionStudioStateMachineSource(pack),
		Warnings: slices.Clone(pack.info.ClipWarnings),
		PackID:   session.PackID, PackDir: session.Cwd, PackRev: pack.info.Rev,
		LocalClips: companionStudioLocalClips(pack), CatalogActions: []string{},
		StateMachineJS:   slices.Contains(pack.files, "state-machine.js") || pack.fileSize("state-machine.js") > 0,
		BrowserConnected: d.companionStudioClients(session.PackID) > 0,
		Selection:        companionStudioSelectionOf(ctx), VRM: ctx.VRM, FileErrors: []string{},
	}
	if out.LocalClips == nil {
		out.LocalClips = []string{}
	}
	if pack.catalog != nil {
		out.ClipCatalog = len(pack.catalog.v2.declared) > 0 || len(pack.catalog.v2.actions) > 0
		for _, entry := range pack.catalog.v2.actions {
			out.CatalogActions = append(out.CatalogActions, entry.Key)
		}
	}
	for _, path := range sortedCompanionKeys(validation) {
		out.FileErrors = append(out.FileErrors, path+": "+validation[path])
	}
	return out, nil
}

func (d *Daemon) companionStudioPreviewValid(pack *companionPack, cmd CompanionStudioPreviewCommand) error {
	switch cmd.Action {
	case "select":
		if (cmd.ClipKey == "") == (cmd.StdRef == "") {
			return errors.New("select needs exactly one of clip_key or std_ref")
		}
		if cmd.StdRef != "" {
			_, err := d.CompanionStudioStdRead(cmd.StdRef)
			return err
		}
		if !companionStudioPreviewClipAvailable(pack, cmd.ClipKey) {
			return errors.New("clip_key " + cmd.ClipKey + " is not a clips-v2 file in this pack; see studio.inspect")
		}
	case "seek":
		if cmd.TimeSec == nil || !companionFinite(*cmd.TimeSec) || *cmd.TimeSec < 0 || *cmd.TimeSec > clipV2MaxTime {
			return errors.New("seek needs a finite time_sec within the clip time range")
		}
	case "play", "pause", "reload":
	default:
		return errors.New("action must be one of select, play, pause, seek, reload")
	}
	if cmd.Action != "select" && (cmd.ClipKey != "" || cmd.StdRef != "") {
		return errors.New("clip_key and std_ref apply only to select")
	}
	if cmd.Action != "seek" && cmd.TimeSec != nil {
		return errors.New("time_sec applies only to seek")
	}
	return nil
}

// CompanionStudioPreview sends one command to the bound pack's Studio tab and
// waits a bounded time for its ack. Without a connected tab it returns at once.
func (d *Daemon) CompanionStudioPreview(ctx context.Context, replyID string, cmd CompanionStudioPreviewCommand) (CompanionStudioPreviewResult, error) {
	session, _, _, err := d.companionStudioBinding(replyID)
	if err != nil {
		return CompanionStudioPreviewResult{}, err
	}
	pack, err := d.companionStudioPack(session.PackID)
	if err != nil {
		return CompanionStudioPreviewResult{}, err
	}
	if err := d.companionStudioPreviewValid(pack, cmd); err != nil {
		return CompanionStudioPreviewResult{}, err
	}
	if d.companionStudioClients(session.PackID) == 0 {
		return CompanionStudioPreviewResult{Connected: false, Note: "no Rig Studio tab is connected for this pack; nothing was sent"}, nil
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return CompanionStudioPreviewResult{}, err
	}
	id := hex.EncodeToString(raw[:])
	data, err := json.Marshal(struct {
		ID       string `json:"id"`
		PackID   string `json:"pack_id"`
		IssuedMS int64  `json:"issued_ms"`
		CompanionStudioPreviewCommand
	}{id, session.PackID, time.Now().UnixMilli(), cmd})
	if err != nil {
		return CompanionStudioPreviewResult{}, err
	}
	ack := make(chan struct{})
	state := &d.companionStudio
	state.mu.Lock()
	b := state.byReply[replyID]
	if b == nil {
		state.mu.Unlock()
		return CompanionStudioPreviewResult{}, errors.New("Studio session closed")
	}
	if b.previewWaiters == nil {
		b.previewWaiters = map[string]chan struct{}{}
	}
	b.previewWaiters[id] = ack
	state.mu.Unlock()
	defer func() {
		state.mu.Lock()
		delete(b.previewWaiters, id)
		state.mu.Unlock()
	}()
	result := CompanionStudioPreviewResult{Connected: true, CommandID: id}
	if d.companionStudioHub(session.PackID).publish("studio-preview", data) == 0 {
		result.Connected, result.Note = false, "the Rig Studio tab disconnected; the command may not run"
		return result, nil
	}
	timer := time.NewTimer(companionStudioPreviewWait)
	defer timer.Stop()
	select {
	case <-ack:
		result.Acked = true
		_, c, _, err := d.companionStudioBinding(replyID)
		if err == nil {
			sel := companionStudioSelectionOf(c)
			result.Selection = &sel
		}
	case <-timer.C:
		result.Note = "the Rig Studio tab did not acknowledge in time; check studio.inspect"
	case <-ctx.Done():
		return result, ctx.Err()
	}
	return result, nil
}

// Inherited visibility follows the published effective catalog, including
// cross-slot suppression by local declarations. It never probes the filesystem.
func companionStudioInheritedClips(pack *companionPack) []string {
	keys := map[string]bool{}
	if companionInheritsBase(pack) {
		var manifest struct {
			Clips companionBaseCatalog `json:"clips_v2"`
		}
		if json.Unmarshal(pack.effectiveManifest, &manifest) == nil {
			for _, raw := range manifest.Clips.Actions {
				var entry struct{ Key string }
				if json.Unmarshal(raw, &entry) == nil && !companionLocalOwnsClip(pack, entry.Key) {
					if _, ok := companionEffectiveClipResource(pack, entry.Key); ok {
						keys[entry.Key] = true
					}
				}
			}
			for key := range manifest.Clips.Sentinels {
				if !companionLocalOwnsClip(pack, key) {
					if _, ok := companionEffectiveClipResource(pack, key); ok {
						keys[key] = true
					}
				}
			}
		}
	}
	out := sortedCompanionKeys(keys)
	if out == nil {
		out = []string{}
	}
	return out
}

func companionStudioStateMachineSource(pack *companionPack) string {
	if _, ok := companionScriptResource(pack); !ok {
		return "none"
	}
	if pack.info.StateMachine.Inherited {
		return "inherited"
	}
	return "local"
}

func companionStudioPreviewClipAvailable(pack *companionPack, key string) bool {
	if slices.Contains(companionStudioInheritedClips(pack), key) {
		return true
	}
	return validCompanionClipKey(key) && pack != nil && pack.catalog != nil && pack.catalog.v2.files[key+companionClipV2Ext]
}
