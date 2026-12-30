package wsdashboard

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdevassets"
)

const (
	companionStateMachineSandboxRoute    = "/companion/state-machine-sandbox"
	companionDefaultStateMachineRoute    = "/api/companion/default-pack/state-machine"
	companionStateMachineReferenceRoute  = "/api/companion/state-machine/reference.js"
	companionStateMachineValidationRoute = companionStudioRoute + "/state-machine-validation"
	// companionStateMachineBridge mirrors BRIDGE_MODULE in the frontend spine.
	companionStateMachineBridge = "companion-state-machine-bridge.mjs"
	companionStateMachineType   = "application/javascript; charset=utf-8"
	// companionStateMachineScriptCSP is defense in depth: the host reads the
	// script as text and runs it only inside the sandbox Worker.
	companionStateMachineScriptCSP = "default-src 'none'; sandbox"
	companionStateMachineReportCap = 16 << 10
	companionStateMachineSummary   = 1024
)

//go:embed assets/companion/state-machine/reference.js
var companionStateMachineReference []byte

// companionScriptClose matches a closing script tag in any letter case.
var companionScriptClose = regexp.MustCompile(`(?i)</script`)

func (d *Daemon) registerCompanionStateMachineRoutes(mux *http.ServeMux) {
	mux.HandleFunc(companionStateMachineSandboxRoute, d.handleCompanionStateMachineSandbox)
	mux.HandleFunc(companionStateMachineReferenceRoute, d.handleCompanionStateMachineReference)
	mux.HandleFunc(companionDefaultStateMachineRoute, d.handleCompanionDefaultStateMachine)
	mux.HandleFunc(companionPacksRoute+"/{id}/state-machine", d.handleCompanionStateMachine)
	mux.HandleFunc(companionSMMemoryRoute, d.handleCompanionStateMachineMemory)
	mux.HandleFunc(companionStateMachineValidationRoute, d.handleCompanionStateMachineValidation)
}

func companionStateMachineSandboxCSP(nonce string) string {
	return "sandbox allow-scripts; default-src 'none'; script-src 'nonce-" + nonce + "' blob:; worker-src blob:; connect-src 'none'"
}

// companionStateMachineBridgeScript returns the generated bridge module ready
// to inline, or a fallback that reports the bridge unavailable to the host.
// "<!--" could switch the HTML parser into script-data escape states, so such
// a module is refused rather than rewritten.
func companionStateMachineBridgeScript(module []byte, err error) (string, bool) {
	if err == nil && !bytes.Contains(module, []byte("<!--")) {
		return companionScriptClose.ReplaceAllString(string(module), `<\/script`), true
	}
	return `parent.postMessage({type:"ready",generationId:0,ok:false,error:"bridge unavailable",durationMs:0},"*");`, false
}

// handleCompanionStateMachineSandbox serves the opaque-origin bridge page the
// host frames with sandbox="allow-scripts". The CSP sandbox directive keeps
// the document at a null origin even when it is opened directly.
func (d *Daemon) handleCompanionStateMachineSandbox(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !companionReadMethod(w, r) {
		return
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	nonce := hex.EncodeToString(raw[:])
	script, module := companionStateMachineBridgeScript(generatedAsset(companionStateMachineBridge))
	kind := ""
	if module {
		kind = ` type="module"`
	}
	page := "<!doctype html>\n<html><head><meta charset=\"utf-8\"><title>state machine sandbox</title></head><body>\n<script" +
		kind + ` nonce="` + nonce + `">` + script + "</script>\n</body></html>\n"
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", companionStateMachineSandboxCSP(nonce))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(page))
	}
}

// liveStateMachineReference shares one read of the live reference script per
// source revision (registered in devassets.go), so a held tree serves its
// last-good bytes or a hold error. A missing live script stays a 404, not a
// recorded build error.
var liveStateMachineReference wsdevassets.Cache[[]byte]

// handleCompanionStateMachineReference serves the built-in reference script
// Studio seeds a new pack script from.
func (d *Daemon) handleCompanionStateMachineReference(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-cache")
	if !companionReadMethod(w, r) {
		return
	}
	data := companionStateMachineReference
	if snap := wsdevassets.Current(); snap.Root != nil {
		root := snap.Root
		dev, err := liveStateMachineReference.Load(snap, func() ([]byte, error) {
			return root.ReadFile(devAssetDir + "/companion/state-machine/reference.js")
		}, nil)
		if err != nil {
			if errors.Is(err, wsdevassets.ErrHeld) && writeLiveAssetError(w, r, snap, err, false) {
				return
			}
			http.NotFound(w, r)
			return
		}
		data = dev
	}
	h := w.Header()
	h.Set("Content-Type", companionStateMachineType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", companionStateMachineScriptCSP)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// handleCompanionDefaultStateMachine serves the once-initialized embedded
// conductor; pack assets and authoring revisions do not affect these bytes.
func (d *Daemon) handleCompanionDefaultStateMachine(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	if r.Method != http.MethodGet {
		h.Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	base := companionBase()
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid companion pack query", http.StatusBadRequest)
		return
	}
	if want, tagged := query["rev"]; tagged {
		if len(want) != 1 || want[0] != base.scriptDigest {
			h.Set("X-Companion-Current-Rev", base.scriptDigest)
			http.Error(w, "companion pack revision changed", http.StatusConflict)
			return
		}
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	etag := "\"" + base.scriptDigest + "\""
	h.Set("ETag", etag)
	h.Set(companionScriptDigestHeader, base.scriptDigest)
	h.Set("Content-Type", companionStateMachineType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", companionStateMachineScriptCSP)
	if etagMatches(strings.Join(r.Header.Values("If-None-Match"), ","), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(base.script)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(base.script)
}

func (d *Daemon) handleCompanionStateMachine(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		d.handleCompanionStateMachinePut(w, r)
		return
	}
	d.serveCompanionPackData(w, r, companionStateMachineType, true, func(pack *companionPack) (companionPackResource, bool) {
		resource, ok := companionScriptResource(pack)
		if ok {
			// Studio keys its smoke report on these bytes: the pack rev also
			// moves on clip and pack.json saves that leave the script alone.
			w.Header().Set(companionScriptDigestHeader, companionServedScriptDigest(pack, resource.data))
		}
		return resource, ok
	})
}

// companionScriptDigestHeader names the served script's content digest.
const companionScriptDigestHeader = "X-Companion-Script-Digest"

// companionServedScript is the script bytes a GET serves: the last good copy
// while the disk copy is broken.
func companionServedScript(pack *companionPack) ([]byte, bool) {
	if pack == nil || pack.info.StateMachine == nil {
		return nil, false
	}
	if pack.info.StateMachine.Inherited && companionInheritsBase(pack) {
		return companionBase().script, true
	}
	resource, ok := companionScriptResource(pack)
	if !ok {
		return nil, false
	}
	if resource.name == "" {
		return resource.data, true
	}
	data, err := pack.fileBytes(resource.name, false)
	return data, err == nil
}

func companionScriptDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (d *Daemon) handleCompanionStateMachinePut(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	local, own := TrustedWrite(r)
	if !local || !own {
		companionWriteError(w, http.StatusForbidden, "a same-origin request from this machine is required")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || (media != "text/javascript" && media != "application/javascript") {
		companionWriteError(w, http.StatusUnsupportedMediaType, "Content-Type must be text/javascript or application/javascript")
		return
	}
	rev, ok := companionIfMatch(r)
	if !ok {
		companionWriteError(w, http.StatusPreconditionRequired, `If-Match with the pack revision ("<rev>") is required`)
		return
	}
	body, ok := companionReadBody(w, r, companionStateMachineCap)
	if !ok {
		return
	}
	if err := validateCompanionStateMachineScript(body); err != nil {
		companionWriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	next, err := d.companionPacks.putStateMachine(d.companionOptions(), id, rev, body, func(pack *companionPack) {
		d.publishCompanionStudio(companionStudioSMUpdated, companionStudioEvent{
			PackID: id, Key: companionStateMachineKey, Path: companionStateMachineFile, ETag: pack.info.Rev, Source: "put",
		})
	})
	if err != nil {
		companionClipFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "packId": id, "etag": next.info.Rev, "bytes": len(body)})
}

type companionStateMachineGuard struct {
	requireRev    bool
	noClobber     bool
	fromInherited bool
}

// putStateMachine writes state-machine.js beside pack.json of an authorable
// local pack and points the manifest at it. Like editPack it holds installMu
// then scanMu, builds the next pack in memory before touching a file, and
// drift-checks pack.json. published runs under scanMu after the swap, so a
// concurrent Notify cannot publish an older revision after it.
func (s *CompanionPackStore) putStateMachine(opts wsconfig.Options, id, rev string, data []byte, published func(*companionPack)) (*companionPack, error) {
	next, _, err := s.putStateMachineGuarded(opts, id, rev, data, companionStateMachineGuard{requireRev: true}, published)
	return next, err
}

func (s *CompanionPackStore) putStateMachineGuarded(opts wsconfig.Options, id, rev string, data []byte, guard companionStateMachineGuard, published func(*companionPack)) (*companionPack, bool, error) {
	if !companionPackID.MatchString(id) || id == "auto" || id == companionDefaultID {
		return nil, false, companionClipRefuse(http.StatusNotFound, "pack not found")
	}
	if !guard.fromInherited {
		if err := validateCompanionStateMachineScript(data); err != nil {
			return nil, false, companionClipRefuse(http.StatusBadRequest, "%s", err.Error())
		}
	}
	paths, err := companionPaths(opts)
	if err != nil {
		return nil, false, err
	}
	s.installMu.Lock()
	defer s.installMu.Unlock()
	s.snapshot(opts)
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	snapshot := s.active.Load()
	pack := snapshot.byID[id]
	if err := companionStudioAuthorable(pack); err != nil {
		return nil, false, err
	}
	if guard.requireRev && rev != pack.info.Rev {
		return nil, false, &companionClipError{status: http.StatusPreconditionFailed, message: "the pack changed since it was loaded; reload it and retry", rev: pack.info.Rev}
	}
	if guard.noClobber {
		sm := pack.info.StateMachine
		if sm == nil {
			return nil, false, companionClipRefuse(http.StatusConflict, "pack has no state machine to materialize")
		}
		if !sm.Inherited {
			if !sm.usable() {
				return nil, false, companionClipRefuse(http.StatusConflict, "local state machine is invalid or missing; repair or remove it first")
			}
			s.fsop("open")
			root, err := openCompanionDirAt(nil, paths.packs)
			if err != nil {
				return nil, false, companionClipRefuse(http.StatusConflict, "the companion pack directory must be a plain directory")
			}
			defer root.Close()
			s.fsop("open")
			dir, err := openCompanionDirAt(root, id)
			if err != nil {
				return nil, false, companionClipRefuse(http.StatusConflict, "the pack directory must be a plain directory")
			}
			defer dir.Close()
			s.fsop("read")
			current, _, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionManifestName, companionManifestCap)
			if err != nil || !bytes.Equal(current, pack.manifest) {
				return nil, false, companionClipRefuse(http.StatusConflict, companionDriftMsg)
			}
			s.fsop("read")
			have, _, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, sm.Path, companionStateMachineCap)
			if err != nil || validateCompanionStateMachineScript(have) != nil || !pack.fileEquals(sm.Path, have) {
				return nil, false, companionClipRefuse(http.StatusConflict, companionDriftMsg)
			}
			return pack, true, nil
		}
	}
	if guard.fromInherited {
		if pack.info.StateMachine == nil || !pack.info.StateMachine.Inherited || !companionInheritsBase(pack) {
			return nil, false, companionClipRefuse(http.StatusConflict, "pack has no inherited state machine to materialize")
		}
		served, ok := companionServedScript(pack)
		if !ok || len(served) == 0 {
			return nil, false, companionClipRefuse(http.StatusConflict, "pack has no effective inherited state machine")
		}
		if err := validateCompanionStateMachineScript(served); err != nil {
			return nil, false, companionClipRefuse(http.StatusConflict, "inherited state machine is invalid: %s", err)
		}
		data = served
	}
	obj, err := companionManifestObject(pack)
	if err != nil {
		return nil, false, err
	}
	companionSetCanonicalStateMachine(obj)
	manifest := pack.manifest
	if encoded := companionEncodeManifest(obj); !companionSameJSON(encoded, pack.manifest) {
		manifest = encoded
	}
	if len(manifest) > companionManifestCap {
		return nil, false, companionClipRefuse(http.StatusRequestEntityTooLarge, "pack.json would exceed the %s limit", companionByteSize(companionManifestCap))
	}
	pack, err = pack.hydrate(false, func(name string) bool { return strings.HasSuffix(name, companionStateMachineExt) })
	if err != nil {
		return nil, false, companionClipRefuse(http.StatusConflict, "%s", err)
	}
	base := *pack
	base.assets = companionCloneAssets(pack.assets)
	base.assets[companionStateMachineFile] = data
	base.info.StateMachine = nil
	others := 0
	for otherID, other := range snapshot.byID {
		if otherID != id && other.info.Source == "local" {
			others += other.size
		}
	}
	next, err := rebuildCompanionPack(&base, manifest, pack.clips, companionCacheCap-others, nil)
	if err != nil {
		return nil, false, companionClipRefuse(http.StatusConflict, "the change would not validate: %s", err)
	}
	size := next.size
	for _, clip := range next.clips {
		size += len(clip)
	}
	if size > companionVrmPackCap || others+size > companionCacheCap {
		return nil, false, companionClipRefuse(http.StatusRequestEntityTooLarge, "the pack would exceed its byte limit")
	}

	s.fsop("open")
	root, err := openCompanionDirAt(nil, paths.packs)
	if err != nil {
		return nil, false, companionClipRefuse(http.StatusConflict, "the companion pack directory must be a plain directory")
	}
	defer root.Close()
	s.fsop("open")
	dir, err := openCompanionDirAt(root, id)
	if err != nil {
		return nil, false, companionClipRefuse(http.StatusConflict, "the pack directory must be a plain directory")
	}
	defer dir.Close()
	s.fsop("read")
	current, perm, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionManifestName, companionManifestCap)
	if err != nil || !bytes.Equal(current, pack.manifest) {
		return nil, false, companionClipRefuse(http.StatusConflict, companionDriftMsg)
	}
	perm |= 0o600
	manifestChanged := !bytes.Equal(manifest, pack.manifest)
	// A pack.json failure rolls the script back to what was on disk before:
	// a file the manifest did not reference yet (or a broken copy behind the
	// last good one in memory) is restored byte for byte, and only a script
	// this call created is removed. Unreadable prior state refuses up front.
	var prior []byte
	var priorPerm fs.FileMode
	priorExists := false
	if guard.noClobber {
		s.fsop("open")
		f, err := openCompanionPackEntry(dir, companionStateMachineFile, false)
		switch {
		case err == nil:
			f.Close()
			return nil, false, companionClipRefuse(http.StatusConflict, "orphan %s exists on disk; inspect or remove it before materializing", companionStateMachineFile)
		case !errors.Is(err, fs.ErrNotExist):
			return nil, false, companionClipRefuse(http.StatusConflict, "%s on disk is not absent; inspect or remove it before materializing", companionStateMachineFile)
		}
	} else if manifestChanged {
		s.fsop("read")
		old, oldPerm, err := readCompanionLocalFileMode(openCompanionPackEntry, dir, companionStateMachineFile, companionVrmPackCap)
		switch {
		case err == nil:
			prior, priorPerm, priorExists = old, oldPerm|0o600, true
		case !errors.Is(err, fs.ErrNotExist):
			return nil, false, companionClipRefuse(http.StatusConflict, "%s on disk is not a readable plain file; move it aside and retry", companionStateMachineFile)
		}
	}
	err = s.writeCompanionFileAt(dir, companionStateMachineFile, data, perm, false, guard.noClobber)
	if err != nil {
		if guard.noClobber && errors.Is(err, fs.ErrExist) {
			return nil, false, companionClipRefuse(http.StatusConflict, "%s already exists on disk; refusing to clobber concurrent file", companionStateMachineFile)
		}
		return nil, false, companionClipRefuse(http.StatusInternalServerError, "cannot write %s: %v", companionStateMachineFile, err)
	}
	if manifestChanged {
		if err := s.writeFileAt(dir, companionManifestName, manifest, perm, false); err != nil {
			msg := "cannot write pack.json; the change was rolled back"
			if guard.noClobber {
				return nil, false, companionClipRefuse(http.StatusInternalServerError, "cannot write pack.json; %s retained on disk to preserve concurrent native writes", companionStateMachineFile)
			}
			if priorExists {
				err = s.writeFileAt(dir, companionStateMachineFile, prior, priorPerm, false)
			} else {
				err = s.removeAt(dir, companionStateMachineFile)
			}
			if err != nil {
				if errors.Is(err, fs.ErrExist) {
					msg = fmt.Sprintf("cannot write pack.json; concurrent edits to %s were preserved", companionStateMachineFile)
				} else {
					msg = "cannot write pack.json or restore the previous script; reload the pack"
				}
			}
			return nil, false, companionClipRefuse(http.StatusInternalServerError, "%s", msg)
		}
	}
	s.active.Store(snapshot.replace(next))
	if published != nil {
		published(next)
	}
	return next, false, nil
}

// companionStateMachineReport is Studio's smoke-run result. Digest is the
// X-Companion-Script-Digest of the script it ran; an older client omits it
// and is matched on the pack rev alone.
type companionStateMachineReport struct {
	PackID string            `json:"packId"`
	ETag   string            `json:"etag"`
	Digest string            `json:"digest,omitempty"`
	OK     *bool             `json:"ok"`
	Steps  json.RawMessage   `json:"steps"`
	Errors []json.RawMessage `json:"errors"`
}

// current reports whether the report describes the script pack serves now.
// The rev is pack-wide, so a clip or pack.json save during the smoke run
// moves it without changing the script; the digest keeps that report.
func (report companionStateMachineReport) current(pack *companionPack) bool {
	if report.Digest == "" {
		return report.ETag == pack.info.Rev
	}
	resource, ok := companionScriptResource(pack)
	return ok && report.Digest == companionServedScriptDigest(pack, resource.data)
}

// handleCompanionStateMachineValidation records the browser Worker's smoke
// run in the Studio binding, so the co-author sees a failure as
// last_validation_error on its next turn. A report for a script the pack no
// longer serves is accepted and dropped: a newer script has superseded it.
func (d *Daemon) handleCompanionStateMachineValidation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !configRouteMethod(w, r, http.MethodPost) {
		return
	}
	local, own := TrustedWrite(r)
	if !local || !own {
		companionWriteError(w, http.StatusForbidden, "a same-origin request from this machine is required")
		return
	}
	body, ok := companionReadBody(w, r, companionStateMachineReportCap)
	if !ok {
		return
	}
	var report companionStateMachineReport
	if err := json.Unmarshal(body, &report); err != nil || report.OK == nil || !companionPackID.MatchString(report.PackID) {
		companionWriteError(w, http.StatusBadRequest, "expected {packId, etag, ok, steps, errors}")
		return
	}
	// The snapshot check and the write share state.mu: PUT and Notify store a
	// new snapshot before publishing under it, so a superseding publish either
	// lands after this write (and clears it) or is seen by the check.
	state := &d.companionStudio
	state.mu.Lock()
	snapshot := d.companionPacks.active.Load()
	var pack *companionPack
	if snapshot != nil {
		pack = snapshot.byID[report.PackID]
	}
	if err := companionStudioAuthorable(pack); err != nil {
		state.mu.Unlock()
		companionClipFail(w, err)
		return
	}
	if !report.current(pack) {
		state.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	binding := state.byPack[report.PackID]
	if binding != nil {
		if *report.OK {
			delete(binding.validation, companionStateMachineFile)
		} else {
			if binding.validation == nil {
				binding.validation = map[string]string{}
			}
			binding.validation[companionStateMachineFile] = companionStateMachineFailure(report)
		}
	}
	state.mu.Unlock()
	if binding == nil {
		companionWriteError(w, http.StatusNotFound, "no Studio session is bound to this pack")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// companionStateMachineFailure condenses a failed smoke run: the step count
// and each error's text (a string or an object's message), bounded.
func companionStateMachineFailure(report companionStateMachineReport) string {
	var steps []json.RawMessage
	_ = json.Unmarshal(report.Steps, &steps)
	var texts []string
	for _, raw := range report.Errors {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			var obj struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(raw, &obj) != nil || obj.Message == "" {
				continue
			}
			text = obj.Message
		}
		if text = strings.TrimSpace(text); text != "" {
			texts = append(texts, text)
		}
	}
	summary := fmt.Sprintf("sandbox smoke run failed after %d steps", len(steps))
	if len(texts) > 0 {
		summary += ": " + strings.Join(texts, "; ")
	}
	if len(summary) > companionStateMachineSummary {
		summary = strings.ToValidUTF8(summary[:companionStateMachineSummary], "") + "..."
	}
	return summary
}
