package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/mcpframe"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type FileWriteSession = wsfs.FileWriteSession
type FileWriteCall = wsfs.FileCall

// failedFileProtection refuses every write when the daemon state directory
// cannot be resolved.
type failedFileProtection struct{ err error }

func (f failedFileProtection) CheckPath(string) error { return f.err }

func (f failedFileProtection) CheckOpened(*os.File, os.FileInfo) error { return f.err }

func isFSWriteTool(name string) bool { return name == "fs.edit" || name == "fs.write" }

func (s *Server) fileWriteTools() bool {
	hostedEntry, _ := s.hostedSessionEntry()
	return s.fileWriteToolsForRole(hostedEntry)
}

func (s *Server) fileWriteToolsForArgs(args map[string]any) bool {
	return s.fileWriteToolsForRole(s.sessionEntryForArgs(args))
}

func (s *Server) fileWriteToolsForRole(entry sessionEntry) bool {
	if entry.companionRole == CompanionRoleRigStudio && s.fileWrites == nil {
		return !s.readOnlyAuthority()
	}
	binding := s.fileWrites
	if s.conversation == "" || binding == nil {
		return false
	}
	authority := binding.AuthorityForCall()
	if !s.scratchWritesAdmitted() && (s.readOnlyAuthority() ||
		(authority != wsfs.AuthorityFull && (authority != wsfs.AuthorityWorkdirWrite || !filepath.IsAbs(binding.Root)))) {
		return false
	}
	backend := s.execCutover
	if backend == "" {
		backend = s.agentAdmissionBackend()
	}
	return s.lifecycleOf(backend).FileWriteTools
}

// scratchWritesAdmitted uses the live call authority, including revocation.
func (s *Server) scratchWritesAdmitted() bool {
	binding := s.fileWrites
	return s.conversation != "" && binding != nil &&
		binding.AuthorityForCall() == wsfs.AuthorityReadOnly &&
		binding.Scratch.WriteRoot(wsfs.AuthorityReadOnly) != ""
}

func (s *Server) callFSWrite(ctx context.Context, id json.RawMessage, name string, args, meta map[string]any, opts dispatchOptions) response {
	raw, err := json.Marshal(args)
	if err != nil {
		return toolTextResponse(id, "", err)
	}
	entry := s.sessionEntryForArgs(args)
	rigStudio := entry.companionRole == CompanionRoleRigStudio
	if rigStudio {
		if !s.isRigStudioConnection() {
			// A keyed caller off the Studio connection still proves its key resolves.
			if _, resolvedEntry, resolveErr := s.resolveToolRootEntry(args, meta); resolveErr != nil {
				return toolTextResponse(id, "", resolveErr)
			} else {
				entry = resolvedEntry
			}
		}
		rawPath, _ := args["path"].(string)
		if _, err := fsResolveRigStudioPath(entry.root, rawPath, true); err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
		}
	}
	// releaseNow releases admitted write authority exactly once: deferred
	// for every early/error return, and invoked immediately after a
	// successful mutation below so the synchronous Studio notify never
	// runs under it.
	releaseWrite := func() {}
	released := false
	releaseNow := func() {
		if released {
			return
		}
		released = true
		releaseWrite()
	}
	// protection builds a fresh guard per inspection and apply, over the
	// connection's own cache and home, the dashboard directory and the one
	// scratch folder the admitted call may write (none for Studio). The
	// authority pinned for the boundary selects how a multiply linked
	// destination is judged: only a full write mutates it in place.
	protection := func(level wsfs.Authority, scratchBase, scratchWriteRoot string) func() wsfs.FileProtection {
		scoped := level == wsfs.AuthorityWorkdirWrite || level == wsfs.AuthorityReadOnly
		return func() wsfs.FileProtection {
			opts := wsdashboard.ModelFileWriteOptions{
				State: s.stateOptions(), Home: s.getenv("HOME"),
				ScratchBase: scratchBase, ScratchWriteRoot: scratchWriteRoot,
				ScopedReplacement: scoped,
			}
			dir, err := s.dashboard.stateDir()
			if err != nil {
				return failedFileProtection{fmt.Errorf("resolve daemon state directory: %w", err)}
			}
			opts.StateDir = dir
			return wsdashboard.NewModelFileWriteProtectionFor(opts)
		}
	}
	// Each branch below pins files' authority and its protection together.
	var files wsfs.Files
	// hinted is the committed mutation's canonical target for the code
	// index write hint; Rig Studio writes never hint.
	hinted := ""
	if rigStudio && s.fileWrites == nil {
		// A Studio session without a durable write binding writes directly,
		// confined to its pack Root.
		files.Root, files.Cwd, files.Authority = entry.root, entry.root, wsfs.AuthorityWorkdirWrite
		files.Protection = protection(files.Authority, "", "")
	} else {
		binding := s.fileWrites
		boundary := func(level wsfs.Authority) wsfs.Files {
			b := wsfs.Files{Root: binding.Root, Cwd: binding.Cwd, Authority: level, ExtraWriteRoots: binding.CurrentGrants().WriteRoots}
			if rigStudio {
				b.Root, b.Cwd = entry.root, entry.root
			} else {
				b.ScratchWriteRoot = binding.Scratch.WriteRoot(level)
				b.ScratchBase = binding.Scratch.CacheRoot
			}
			b.Protection = protection(level, b.ScratchBase, b.ScratchWriteRoot)
			return b
		}

		callID, _ := meta[mcpframe.ToolCallIDMeta].(string)
		if strings.TrimSpace(callID) == "" {
			if binding.Record != nil {
				return toolTextResponse(id, "", fmt.Errorf("%s: the active model call identity is required", name))
			}
			if opts.doCall != nil {
				callID = opts.doCall.id
			} else {
				callID = "mcp:" + string(id)
			}
		}
		call := FileWriteCall{ID: callID, Tool: name, Arguments: raw}
		if opts.doCall != nil {
			call.ID = fmt.Sprintf("%s#%d", opts.doCall.id, opts.inner.Step)
			call.Outer = &wsfs.FileCallOuter{ID: opts.doCall.id, Seq: opts.inner.Step, Script: opts.doCall.script}
		}
		rawPath, _ := args["path"].(string)
		leasedRoot := ""
		release, approvedOutside, err := admitFileWrite(ctx, binding, &call, opts, func(level wsfs.Authority) (string, wsfs.WriteTargetClass, error) {
			// Only this admission attempt may supply a lease root. An approval
			// releases authority, so a retry must verify the durable lease again.
			leasedRoot = ""
			b := boundary(level)
			if b.LexicallyInBoundary(rawPath) {
				// An ordinary in-worktree write skips the classifier's
				// filesystem pass; the mutation's own check still resolves it,
				// and a link out of the roots is refused there, unprompted.
				return "", wsfs.WriteTargetInBoundary, nil
			}
			target, class, err := b.ClassifyWrite(rawPath)
			if class != wsfs.WriteTargetOutside || rigStudio || level != wsfs.AuthorityWorkdirWrite {
				return target, class, err
			}
			lexical, resolveErr := b.ResolvePath(rawPath)
			if resolveErr != nil {
				return "", wsfs.WriteTargetDenied, resolveErr
			}
			root := s.leasedWriteRoot(b.Root, lexical, target)
			if root == "" {
				return target, class, err
			}
			if !pathUnder(root, target) {
				// A link out of a leased checkout is refused without approval,
				// including a link into another checkout owned by this caller.
				return target, wsfs.WriteTargetDenied, err
			}
			leasedRoot = root
			return target, wsfs.WriteTargetInBoundary, nil
		})
		if err != nil {
			return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
		}
		releaseWrite = release
		defer releaseNow()
		files = boundary(call.Authority)
		if leasedRoot != "" && call.Authority == wsfs.AuthorityWorkdirWrite {
			// Never append into the grant slice's backing array. The lease is
			// private to this mutation and uses the ordinary wsfs safety checks.
			files.ExtraWriteRoots = append(slices.Clip(files.ExtraWriteRoots), leasedRoot)
		}
		files.ApprovedOutsideTarget = approvedOutside
		if !rigStudio {
			if binding.Scratch.Enabled() {
				files.Written = func(target string, delta int64) {
					if root, ok := wsstate.ScratchRootReplyIDOf(binding.Scratch.CacheRoot, target); ok {
						wsstate.AddScratchOccupancy(root, delta)
					}
				}
			}
			// Compose the write hint after scratch tracking: it only records
			// the target, and the hint runs once authority is released.
			scratchWritten := files.Written
			files.Written = func(target string, delta int64) {
				if scratchWritten != nil {
					scratchWritten(target, delta)
				}
				hinted = target
			}
		}
		if binding.Record != nil {
			files.RecordMutation = func(ctx context.Context, intent wsfs.FileIntent) error {
				call.Intent = intent
				return binding.Record(ctx, call)
			}
		}
		if rigStudio {
			files.Root, files.Cwd = entry.root, entry.root
		}
	}
	var text string
	if name == "fs.edit" {
		text, err = files.Edit(ctx, raw)
	} else {
		text, err = files.Write(ctx, raw)
	}
	if err != nil {
		return toolTextResponse(id, "", fmt.Errorf("%s: %w", name, err))
	}
	// The mutation is complete: release write authority exactly once before
	// the synchronous Studio notify below, so a long daemon rescan waiting
	// on pack-store locks (syncMu/installMu/scanMu) cannot retain the
	// session admission read lock and block admission.Lock callers (e.g.
	// closeDurableIf). Deferred releaseNow above remains the safety net for
	// every early/error return and is a no-op after this call.
	releaseNow()
	// Mark the code index dirty for the written path so a same-script
	// fs.grep sees it; this never creates a manager or indexes a cold root.
	if hinted != "" {
		key, _ := args["session_key"].(string)
		s.hintCodeIndexWrite(hinted, key)
	}
	// Refresh the Studio pack snapshot synchronously so same-turn (including
	// same ws/do script) inspect and preview calls observe the write right
	// away. Non-Rig-Studio writes skip this entirely. A nil studio or an
	// off-Studio-connection caller makes studioReplyID fail, which (mirroring
	// studio_file.go) skips the notify silently; a sync error folds into the
	// completed write's result as an advisory note (studioRefreshNote) and
	// never fails it.
	if rigStudio && s.studio != nil {
		if replyID, replyErr := s.studioReplyID(); replyErr == nil {
			if syncErr := s.studio.NotifyCompanionStudioFiles(replyID); syncErr != nil {
				text = studioRefreshNote(text, syncErr)
			}
		}
	}
	return toolTextResponse(id, text, nil)
}

// studioRefreshNote folds a Studio rescan failure into a completed write
// result without failing it or corrupting its shape: JSON object results
// (format=json write/edit) gain an additive "warning" field so ws/do and
// direct JSON callers still decode valid JSON; text results keep the
// plain-text suffix (mirroring studio_file.go).
func studioRefreshNote(text string, syncErr error) string {
	note := fmt.Sprintf("studio refresh note: %v", syncErr)
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &obj) != nil || obj == nil {
		return text + "\n" + note
	}
	rawNote, err := json.Marshal(note)
	if err != nil {
		return text + "\n" + note
	}
	obj["warning"] = rawNote
	rawObj, err := json.Marshal(obj)
	if err != nil {
		return text + "\n" + note
	}
	return string(rawObj)
}

func admitFileWrite(ctx context.Context, binding *FileWriteSession, call *FileWriteCall, opts dispatchOptions, classify func(wsfs.Authority) (string, wsfs.WriteTargetClass, error)) (func(), string, error) {
	acquire := func() func() {
		if binding.HoldAuthority == nil && binding.CurrentAuthority == nil && binding.PerCallAuthority != nil {
			level, release := binding.PerCallAuthority(true)
			call.Authority = level
			return release
		}
		release := func() {}
		if binding.HoldAuthority != nil {
			release = binding.HoldAuthority()
		}
		call.Authority = binding.AuthorityForCall()
		return release
	}
	release := acquire()
	if classify != nil && call.Authority == wsfs.AuthorityWorkdirWrite {
		target, class, err := classify(call.Authority)
		switch class {
		case wsfs.WriteTargetDenied:
			release()
			return nil, "", err
		case wsfs.WriteTargetOutside:
			if binding.ApproveOutside == nil {
				release()
				return nil, "", err
			}
			// Outside approval is per target and never consumes the script's mutation cache.
			release()
			err := func() error {
				if opts.inner != nil {
					opts.inner.PauseTimer()
					defer opts.inner.ResumeTimer()
				}
				return binding.ApproveOutside(ctx, *call, target)
			}()
			if err != nil {
				return nil, "", err
			}
			release = acquire()
			if err := ctx.Err(); err != nil {
				release()
				return nil, "", err
			}
			if call.Authority == wsfs.AuthorityFull {
				return release, "", nil
			}
			if call.Authority != wsfs.AuthorityWorkdirWrite {
				release()
				return nil, "", fmt.Errorf("the session's authority changed while the write waited for approval; nothing was written")
			}
			current, class, err := classify(call.Authority)
			if class == wsfs.WriteTargetDenied {
				release()
				return nil, "", err
			}
			if class == wsfs.WriteTargetInBoundary {
				return release, "", nil
			}
			if current != target {
				release()
				return nil, "", fmt.Errorf("the write's target changed while it waited for approval; nothing was written")
			}
			return release, target, nil
		}
	}
	if opts.doCall != nil && opts.doCall.refusal != nil {
		release()
		return nil, "", opts.doCall.refusal
	}
	recheck := false
	if call.Authority == wsfs.AuthorityWorkdirWrite && binding.Approve != nil &&
		(opts.doCall == nil || !opts.doCall.approved) {
		release()
		approve := func() error {
			if opts.inner != nil {
				opts.inner.PauseTimer()
				defer opts.inner.ResumeTimer()
			}
			return binding.Approve(ctx, *call)
		}
		err := approve()
		if opts.doCall != nil {
			opts.doCall.approved, opts.doCall.refusal = err == nil, err
		}
		if err != nil {
			return nil, "", err
		}
		release = acquire()
		recheck = true
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, "", err
	}
	if recheck && classify != nil {
		// Ordinary approval does not authorize an outside target. In
		// particular, a lease removed during its callback must fail closed.
		if _, class, err := classify(call.Authority); class != wsfs.WriteTargetInBoundary {
			release()
			return nil, "", err
		}
	}
	return release, "", nil
}
