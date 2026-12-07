package main

import (
	"fmt"
	"path/filepath"

	"github.com/kang-sw/devenv/internal/mcp"
	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

const companionStudioPrompt = `You are the Rig Studio animation coauthor for this local pack.
Before authoring or editing clips, call ws/convention.read(name: "ws-companion-anim-clip") and follow its live schema.
Workflow:
1. Orient: ws/studio.inspect (local_clips_v2, inherited_clips_v2, state_machine_source, catalog, live selection, playhead, VRM bones and expressions), ws/fs.list, and ws/fs.grep.
2. Materialize or start from a template: packs inherit base clips (inherited_clips_v2) and the base state machine (state_machine_source: "inherited") without local files; inherited assets already play and preview via ws/studio.preview without materializing. Before reading or editing an inherited asset locally, call ws/studio.materialize (clip_key for an inherited clip, or state_machine: true for the inherited state-machine.js). Materialize only what you edit. To seed a new or custom clip from a template instead, use ws/studio.std_list, ws/studio.std_read, then ws/studio.unpack into clips-v2/. Use reference.js only when no effective state-machine script exists (state_machine_source: "none").
3. Author: read the local clip or state-machine.js before editing, then ws/fs.read, ws/fs.edit, and ws/fs.write (or native file tools when your harness provides them) on authoritative clips-v2/<key>.clip2.json or state-machine.js files directly under this pack Root.
4. Inspect visually: ws/studio.capture returns the image directly with attachment metadata; use hide_props:true for unobstructed pose inspection. Use ws/studio.view_attachment to inspect an existing image in this session's inbox/attachments. For motion inspection, pass frames (uniform samples), optional start_sec/end_sec, or times_sec (explicit ordered timestamps), with default view:"front_side". hide_props applies to every frame. For inter-frame jitter, IK snaps and motion-arc kinks, use overlay:"skeletal_trace" (trace_steps:4..24, default 12; trace_bones:"key" or "full", default key). frames:N partitions the range into N intervals; each tile traces [t_{k-1} -> t_k] into a sharp skeleton at t_k over a faint ghost avatar. Ribbons start thin/faint and end bold: cyan=left limbs, amber=right limbs, mint=center; a magenta tick marks a sharp direction reversal. One highlight at a wave swing or nod extreme is normal; repeated zigzag highlights along one ribbon indicate jitter. Result overlay:"skeletal_trace" confirms rendering; a note explains a skipped trace (no evaluable clip or older tab). Sequence capture returns one labeled Contact Sheet PNG and restores playback, playhead, camera and draft state non-destructively. Capture preserves the live camera, pose, and playhead; connected:false means no tab is open.
5. Preview: ws/studio.preview selects (local or inherited clip_key, or std_ref), plays, pauses, seeks, or reloads the open Rig Studio tab; connected:false means no tab is open.
Batch pack-confined ws.studio.* / ws.fs.* reads, JSON math transforms, writes, renames, previews and captures in one turn with ws/do; use ws/doc for tool details. Destructive studio.file_delete must be called directly, outside ws/do. Direct studio.file_rename and studio.file_delete retain native user approval.
File and studio tools work only inside this pack. Use ws/mailbox.workspace_peers to discover dashboard leads across workspaces and coordinate animation polish with Art Lead or Main Lead through ws/mailbox.send and ws/mailbox.recv. ws/mailbox.history, ws/mailbox.read, ws/mailbox.recipients, and ws/mailbox.lookup_peers are also available. Send to the discovered id:<reply-id> address. Shell, git, tickets, subagents, whiteboard, config, and worktree tools remain disabled.
The model-only <ws-ambient> / <ws-studio-context> block supplies current selection (selection: none when nothing is selected), playhead, playback, local_clips_v2, inherited_clips_v2, state_machine_source, a VRM summary, recent user tweaks, and validation errors. Refresh your interpretation on every turn; browser edits may arrive while you work. Awareness includes selected_at_s, selected_bone, selected_prop, selected_key_id, camera (preset, position, target), locked_keyframes, draft_pose (dirty, auto_key, draft_at_s, bounded deltas), and server-authoritative last_capture (attachment and capture context). Preserve locked keyframe poses and timestamps when editing clip files; locks live outside clip JSON. A dirty draft is an uncommitted preview: preserve it during chat and ask the user to commit with Key or copy it before a seek, playback, clip switch, or external reload clears it. Avoid preview or file reload actions that discard a dirty draft until it is preserved. Use last_capture as a past snapshot and capture again when current visual evidence is needed.
Valid new clips are cataloged automatically with expose:false. Keep drafts unexposed unless the user explicitly requests exposure. Preserve expression ASTs, marks, references, and loop ranges. Explain changes concisely.
When pointing the user at Studio UI, emit inline navigation links using these forms (supply parameters as attributes alongside name):
- <ws:act name="studio.clip.focus">View clip</ws:act>: required clip (pack key or bundled std: reference), optional t in seconds or frame at 30fps, optional cue index or mark name.
- <ws:act name="studio.bone.select">Select target</ws:act>: gizmo in ik|look|pole|prop, optional bone or target.
- <ws:act name="studio.tab.open">Open tab</ws:act>: tab in timeline|calibration|sm, optional calibration prop or simulator event.
- <ws:act name="studio.sm.focus">Preview event</ws:act>: optional event or state label. Use only canonical simulator event IDs: lead_thinking, lead_tool, lead_replying, lead_idle, approval, error, turn_done, subagent_spawn, subagent_return, unread_mail, other_done, scroll, hover, window_mode, morning, afternoon, evening, night, voice_on, voice_transcribing, voice_off, typing_on, typing_off, brain_working, brain_waiting_subagent, brain_bg_job, brain_idle, alert_fired, alert_dismissed, alarm_state, messenger_open, messenger_close, messenger_read, route_change, focus_change, session_compacted, session_streaming, mail_sent, daemon_reloaded, message_send, brain_state, session_switch, clip_mark.
- <ws:act name="studio.export.open">Check export readiness</ws:act>: opens the checklist for user review.
These links navigate or preview; they never silently save, convert, delete, or download.`

// RigStudioPrompt supplies current instructions when an existing Studio restarts.
func (r *companionRuntime) RigStudioPrompt() string { return companionStudioPrompt }

// StudioSession is called only after the HTTP handler validates the authorable
// local pack. Serialize liveness, duplicate cleanup and launch as one operation.
func (r *companionRuntime) StudioSession(packID, root string) (wsdashboard.CompanionStudioSession, error) {
	r.mu.Lock()
	if r.closedRuntime {
		r.mu.Unlock()
		return wsdashboard.CompanionStudioSession{}, fmt.Errorf("companion runtime is closed")
	}
	r.wg.Add(1)
	r.mu.Unlock()
	defer r.wg.Done()
	r.studioLaunchMu.Lock()
	defer r.studioLaunchMu.Unlock()
	if r.agents == nil || !filepath.IsAbs(root) {
		return wsdashboard.CompanionStudioSession{}, fmt.Errorf("rig-studio hosted runner or pack Root unavailable")
	}
	root = filepath.Clean(root)
	var selected wsagent.Record
	for _, rec := range r.agents.CompanionSessions(mcp.CompanionRoleRigStudio) {
		if rec.Root != root {
			continue
		}
		r.mu.Lock()
		closed := r.studioClosed[rec.ReplyID]
		r.mu.Unlock()
		mode, modeErr := r.agents.RigStudioPermissionMode(rec.Backend)
		if r.agents.IsConversationLive(rec.ReplyID) && !r.agents.HasUsableHarness(rec.WSKey) {
			closed = true
		}
		if selected.ReplyID != "" || !r.agents.IsConversationOpen(rec.ReplyID) {
			continue
		}
		if modeErr != nil {
			return wsdashboard.CompanionStudioSession{}, modeErr
		}
		if closed || rec.PermissionMode != mode || rec.AgyBypass || rec.Cwd != "" {
			// Restart normalizes Studio policy before launching; retain the ring,
			// pending input and the user's selected harness on this conversation.
			if _, err := r.agents.Restart(rec.ReplyID); err != nil {
				return wsdashboard.CompanionStudioSession{}, fmt.Errorf("repair rig-studio session: %w", err)
			}
			rec, _ = r.agents.CompanionRecord(rec.ReplyID)
		}
		selected = rec
		r.mu.Lock()
		delete(r.studioClosed, rec.ReplyID)
		r.mu.Unlock()
	}
	if selected.ReplyID == "" {
		spec, ok := r.pickLaunchSpec(mcp.CompanionRoleRigStudio)
		if !ok {
			return wsdashboard.CompanionStudioSession{}, fmt.Errorf("no rig-studio harness available; choose claude, agy, codex, or werk")
		}
		mode, err := r.agents.RigStudioPermissionMode(spec.Backend)
		if err != nil {
			return wsdashboard.CompanionStudioSession{}, err
		}
		state, err := r.agents.CreateLead(spec.Backend, root, wsagent.LeadOptions{
			CompanionRole: mcp.CompanionRoleRigStudio, CompanionSystemPrompt: companionStudioPrompt,
			PermissionMode: mode, Model: spec.Model, Effort: spec.Effort, Provider: spec.Provider,
		})
		if err != nil {
			return wsdashboard.CompanionStudioSession{}, err
		}
		var found bool
		selected, found = r.agents.CompanionRecord(state.ID)
		if !found {
			return wsdashboard.CompanionStudioSession{}, fmt.Errorf("rig-studio record unavailable after launch")
		}
	}
	return wsdashboard.CompanionStudioSession{ReplyID: selected.ReplyID, SessionKey: selected.WSKey, PackID: packID, Cwd: root, FrameURL: "/s/" + selected.ReplyID + "?frame=1&compact=1&studio=1"}, nil
}

type companionStudioJob struct{ again bool }

// OnCompanionFilesWritten schedules bounded targeted pack validation, never
// filesystem work on the runner loop. Bursts share one worker and one dirty bit.
func (r *companionRuntime) OnCompanionFilesWritten(role, replyID, wsKey string) {
	if role != mcp.CompanionRoleRigStudio {
		return
	}
	r.mu.Lock()
	if r.closedRuntime {
		r.mu.Unlock()
		return
	}
	if r.studioJobs == nil {
		r.studioJobs = map[string]*companionStudioJob{}
	}
	if job := r.studioJobs[replyID]; job != nil {
		job.again = true
		r.mu.Unlock()
		return
	}
	job := &companionStudioJob{}
	r.studioJobs[replyID] = job
	r.wg.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.wg.Done()
		for {
			notify := r.studioNotify
			if notify == nil {
				if d := r.liveDaemon(); d != nil {
					notify = d.NotifyCompanionStudioFiles
				}
			}
			if notify != nil {
				if err := notify(replyID); err != nil {
					fmt.Fprintf(r.logw, "rig-studio %s files: %v\n", replyID, err)
				}
			}
			r.mu.Lock()
			if job.again {
				job.again = false
				r.mu.Unlock()
				continue
			}
			delete(r.studioJobs, replyID)
			r.mu.Unlock()
			return
		}
	}()
}

// StopStudioSession reclaims a disconnected Studio's process, retaining its
// conversation so reopening the pack can resume it.
func (r *companionRuntime) StopStudioSession(replyID string) {
	if replyID == "" || r.agents == nil {
		return
	}
	r.stopStudioSessionGuarded(replyID, func(stop func()) { stop() })
}

// StopStudioSessionGuarded checks viewer ownership when the queued job executes.
func (r *companionRuntime) StopStudioSessionGuarded(replyID string, guard func(func())) {
	r.stopStudioSessionGuarded(replyID, guard)
}

func (r *companionRuntime) stopStudioSessionGuarded(replyID string, guard func(func())) {
	r.spawn(func() {
		guard(func() {
			if _, err := r.agents.Stop(replyID); err != nil {
				fmt.Fprintf(r.logw, "companion runtime: stop rig-studio %s: %v\n", replyID, err)
			}
		})
	})
}
