package wsdashboard

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// CompanionStudioMaterializeResult reports the outcome of materializing one
// effective inherited embedded clip or state machine into the bound Studio
// local pack.
type CompanionStudioMaterializeResult struct {
	Kind         string `json:"kind"`
	Key          string `json:"key,omitempty"`
	Slot         string `json:"slot,omitempty"`
	Path         string `json:"path"`
	PackRev      string `json:"pack_rev"`
	AlreadyLocal bool   `json:"already_local"`
}

// CompanionStudioMaterialize copies one effective inherited asset (either an
// embedded v2 clip from companionBase or the effective inherited state machine)
// into the bound local pack for replyID under transactional pack locks. Already
// valid local assets are strict zero-write no-ops; orphan files, broken local
// assets, and legacy v1 collisions are refused without clobbering.
func (d *Daemon) CompanionStudioMaterialize(replyID, clipKey string, stateMachine bool) (CompanionStudioMaterializeResult, error) {
	var zero CompanionStudioMaterializeResult
	if d == nil {
		return zero, errors.New("studio daemon is unavailable")
	}
	key := strings.TrimSpace(clipKey)
	if (key == "" && !stateMachine) || (key != "" && stateMachine) {
		return zero, companionClipRefuse(http.StatusBadRequest, "specify exactly one of clip_key or state_machine")
	}
	session, _, _, err := d.companionStudioBinding(replyID)
	if err != nil {
		return zero, err
	}
	if stateMachine {
		return d.materializeStudioStateMachine(session.PackID)
	}
	return d.materializeStudioClip(session.PackID, key)
}

func (d *Daemon) materializeStudioStateMachine(id string) (CompanionStudioMaterializeResult, error) {
	var zero CompanionStudioMaterializeResult
	published := func(next *companionPack) {
		d.publishCompanionStudio(companionStudioSMUpdated, companionStudioEvent{
			PackID: id,
			Key:    companionStateMachineKey,
			Path:   companionStateMachineFile,
			ETag:   next.info.Rev,
			Source: "materialize",
		})
	}
	next, alreadyLocal, err := d.companionPacks.putStateMachineGuarded(
		d.companionOptions(),
		id,
		"",
		nil,
		companionStateMachineGuard{requireRev: false, noClobber: true, fromInherited: true},
		published,
	)
	if err != nil {
		return zero, err
	}
	smPath := companionStateMachineFile
	if next.info.StateMachine != nil && next.info.StateMachine.Path != "" {
		smPath = next.info.StateMachine.Path
	}
	return CompanionStudioMaterializeResult{
		Kind:         "state_machine",
		Path:         smPath,
		PackRev:      next.info.Rev,
		AlreadyLocal: alreadyLocal,
	}, nil
}

func (d *Daemon) materializeStudioClip(id, key string) (CompanionStudioMaterializeResult, error) {
	var zero CompanionStudioMaterializeResult
	if !validCompanionClipKey(key) {
		return zero, companionClipRefuse(http.StatusBadRequest, "invalid clip key %q", key)
	}
	baseSlot, entryRaw, clipData, inBase := companionBaseClipEntry(key)
	var basePlan func(*companionPack) (*companionClipChange, error)
	if inBase {
		var err error
		basePlan, err = planCompanionClipV2Put(key, companionStudioPutBody(clipData, entryRaw))
		if err != nil {
			return zero, err
		}
	}

	var alreadyLocal bool
	var resultSlot string
	plan := func(pack *companionPack) (*companionClipChange, error) {
		if companionLegacyOwnsClip(pack, key) {
			return nil, companionClipRefuse(http.StatusConflict, "clip key %q is owned by a legacy v1 clip", key)
		}
		if cat := pack.catalog; cat != nil && cat.v2.owns(key) {
			if !cat.v2.declared[key] {
				return nil, companionClipRefuse(http.StatusConflict, "orphan local clip %q exists on disk without a catalog entry; repair or remove it before materializing", key)
			}
			localSlot := companionLocalClipV2Slot(cat.v2, key)
			file := companionClipV2File(key)
			if localSlot == "" || pack.clips[file] == nil || cat.v2.deps[file] == nil {
				return nil, companionClipRefuse(http.StatusConflict, "local clip %q is invalid or missing; repair or remove it first", key)
			}
			alreadyLocal = true
			resultSlot = localSlot
			// Return a v2 target with no file/manifest edits so editPack validates
			// on-disk hashes and exits with zero writes and unchanged PackRev.
			return &companionClipChange{v2: &companionClipV2Mutation{key: key}}, nil
		}
		if !companionInheritsBase(pack) {
			return nil, companionClipRefuse(http.StatusConflict, "pack %q does not inherit base clips", id)
		}
		if !inBase || basePlan == nil {
			return nil, companionClipRefuse(http.StatusNotFound, "clip %q is not an inherited clip of pack %q", key, id)
		}
		if baseSlot == "action" {
			obj, err := companionManifestObject(pack)
			if err != nil {
				return nil, err
			}
			v2, err := companionClipV2Object(obj)
			if err != nil {
				return nil, err
			}
			items, err := companionActionItems(v2)
			if err != nil {
				return nil, err
			}
			if len(companionActionIndices(items, key)) == 0 && len(items) >= companionActionsMax {
				return nil, companionClipRefuse(http.StatusConflict, "clips_v2.actions is at the %d-entry cap", companionActionsMax)
			}
		}
		change, err := basePlan(pack)
		if err != nil {
			return nil, err
		}
		// Copy embedded bytes verbatim rather than re-encoding the validated JSON,
		// and require atomic no-replace publication so a concurrent native writer
		// created before publication is never clobbered.
		change.write, change.data = companionClipV2File(key), clipData
		change.noReplace = true
		alreadyLocal = false
		resultSlot = baseSlot
		return change, nil
	}

	res, err := d.companionPacks.editPackWithOptions(d.companionOptions(), id, "", false, plan)
	if err != nil {
		return zero, err
	}
	if !alreadyLocal {
		d.companionStudioSaved(id, key, "materialize")
	}
	return CompanionStudioMaterializeResult{
		Kind:         "clip_v2",
		Key:          key,
		Slot:         resultSlot,
		Path:         companionClipV2File(key),
		PackRev:      res.Pack.Rev,
		AlreadyLocal: alreadyLocal,
	}, nil
}

func companionBaseClipEntry(key string) (slot string, entry json.RawMessage, clip []byte, ok bool) {
	base := companionBase()
	if base == nil {
		return "", nil, nil, false
	}
	if raw, exists := base.catalog.Sentinels[key]; exists {
		clip = base.clips[key]
		if len(clip) == 0 {
			return "", nil, nil, false
		}
		return "sentinel", raw, clip, true
	}
	for _, raw := range base.catalog.Actions {
		var head struct {
			Key string `json:"key"`
		}
		if json.Unmarshal(raw, &head) == nil && head.Key == key {
			clip = base.clips[key]
			if len(clip) == 0 {
				return "", nil, nil, false
			}
			return "action", raw, clip, true
		}
	}
	return "", nil, nil, false
}

func companionLocalClipV2Slot(v2 companionClipV2Catalog, key string) string {
	if _, ok := v2.sentinels[key]; ok {
		return "sentinel"
	}
	for _, entry := range v2.actions {
		if entry.Key == key {
			return "action"
		}
	}
	return ""
}
