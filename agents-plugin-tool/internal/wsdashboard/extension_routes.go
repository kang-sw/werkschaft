package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
)

const extensionsRoutePrefix = "/api/extensions"

const (
	extensionAPIReadLimit  = 128 << 10
	extensionEnableWaitMax = 1500 * time.Millisecond
)

func (d *Daemon) registerExtensionRoutes(mux *http.ServeMux) {
	mux.HandleFunc(extensionsRoutePrefix, d.handleExtensionsOverview)
	mux.HandleFunc(extensionsRoutePrefix+"/sources/fetch", d.handleExtensionSourceFetch)
	mux.HandleFunc(extensionsRoutePrefix+"/sources/install", d.handleExtensionSourceInstall)
	mux.HandleFunc(extensionsRoutePrefix+"/sources/token", d.handleExtensionSourceToken)
	mux.HandleFunc(extensionsRoutePrefix+"/local/inspect", d.handleExtensionLocalInspect)
	mux.HandleFunc(extensionsRoutePrefix+"/local/register", d.handleExtensionLocalRegister)
	mux.HandleFunc(extensionsRoutePrefix+"/local/unregister", d.handleExtensionLocalUnregister)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/enable", d.handleExtensionEnable)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/run-mode", d.handleExtensionRunMode)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/restart", d.handleExtensionRestart)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/uninstall", d.handleExtensionUninstall)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/config", d.handleExtensionConfig)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/test-connection", d.handleExtensionTestConnection)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/auth/submit", d.handleExtensionAuthSubmit)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/webhook-secret", d.handleExtensionWebhookSecret)
	mux.HandleFunc(extensionsRoutePrefix+"/{id}/blobs/{blob_id}", d.handleExtensionBlobServe)
	d.registerExtensionPanelRoutes(mux)
}

type extensionSourceView struct {
	URL            string `json:"url"`
	Error          string `json:"error,omitempty"`
	TokenSet       bool   `json:"token_configured,omitempty"`
	TokenMasked    string `json:"token_masked,omitempty"`
	TokenUpdatedAt string `json:"token_updated_at,omitempty"`
}

type extensionStateView struct {
	InstanceID       string         `json:"instance_id"`
	Enabled          bool           `json:"enabled"`
	RunMode          string         `json:"run_mode,omitempty"`
	EffectiveRunMode string         `json:"effective_run_mode"`
	Config           map[string]any `json:"config"`
}

type extensionItemView struct {
	LocalDev         bool                             `json:"local_dev,omitempty"`
	LocalDir         string                           `json:"local_dir,omitempty"`
	LocalError       string                           `json:"local_error,omitempty"`
	ID               string                           `json:"id"`
	Manifest         ExtensionManifest                `json:"manifest"`
	Receipt          *ExtensionReceipt                `json:"receipt,omitempty"`
	TrustValid       bool                             `json:"trust_valid"`
	State            extensionStateView               `json:"state"`
	Auth             wscred.ExtensionPluginAuthStatus `json:"auth"`
	Runtime          wsext.PluginSnapshot             `json:"runtime"`
	OAuthCallbackURL string                           `json:"oauth_callback_url"`
}

type extensionsOverviewResponse struct {
	Sources      []extensionSourceView `json:"sources"`
	Extensions   []extensionItemView   `json:"extensions"`
	ScanErrors   []companionPackError  `json:"scan_errors,omitempty"`
	CacheEnabled bool                  `json:"cache_enabled"`
	CacheError   string                `json:"cache_error,omitempty"`
	Port         int                   `json:"port"`
}

func (d *Daemon) handleExtensionsOverview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !companionReadMethod(w, r) {
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		return
	}

	resp := d.buildExtensionsOverview()
	writeJSON(w, http.StatusOK, resp)
}

func (d *Daemon) buildExtensionsOverview() extensionsOverviewResponse {
	opts := d.companionOptions()
	credStore := d.extensionCredStore()

	tokenByURL := map[string]wscred.ExtensionSourceTokenStatus{}
	if credStore != nil {
		if list, err := credStore.ExtensionSourceTokenStatuses(); err == nil {
			for _, st := range list {
				tokenByURL[st.SourceURL] = st
			}
		}
	}

	rawSources := d.extensionSourcesRaw()
	parsedSources := parseExtensionSources(rawSources)
	sources := make([]extensionSourceView, 0, len(parsedSources))
	for _, entry := range parsedSources {
		sv := extensionSourceView{
			URL:   entry.URL,
			Error: entry.Error,
		}
		if tok, ok := tokenByURL[entry.URL]; ok && tok.Configured {
			sv.TokenSet = true
			sv.TokenMasked = tok.Masked
			sv.TokenUpdatedAt = tok.UpdatedAt
		}
		sources = append(sources, sv)
	}

	scanRes := d.extensions.scanAll(opts)
	items := make([]extensionItemView, 0, len(scanRes.Installed)+len(scanRes.ShadowedLocal))
	for _, ext := range scanRes.Installed {
		spec := ToExtensionPluginSpec(ext)
		var runtimeSnap wsext.PluginSnapshot
		if d.extSupervisor != nil {
			if snap, ok := d.extSupervisor.Snapshot(ext.ID); ok {
				runtimeSnap = snap
			} else if snap, err := d.extSupervisor.Register(spec, false); err == nil {
				runtimeSnap = snap
			}
		}
		items = append(items, d.buildExtensionItemView(ext, spec, runtimeSnap))
	}

	for _, ext := range scanRes.ShadowedLocal {
		items = append(items, d.buildShadowedLocalItemView(ext))
	}

	return extensionsOverviewResponse{
		Sources:      sources,
		Extensions:   items,
		ScanErrors:   scanRes.Errors,
		CacheEnabled: d.extCache != nil,
		CacheError:   d.extCacheErr,
		Port:         d.endpoint.Port,
	}
}

func (d *Daemon) buildExtensionItemView(ext InstalledExtension, spec wsext.PluginSpec, runtimeSnap wsext.PluginSnapshot) extensionItemView {
	stateView := extensionStateView{
		InstanceID:       runtimeSnap.InstanceID,
		Enabled:          runtimeSnap.Enabled,
		EffectiveRunMode: runtimeSnap.RunMode,
		Config:           map[string]any{},
	}
	if d.extState != nil {
		if st, ok, err := d.extState.Get(ext.ID); err == nil && ok {
			stateView.InstanceID = st.InstanceID
			stateView.Enabled = st.Enabled
			stateView.RunMode = st.RunMode
			stateView.EffectiveRunMode = st.EffectiveRunMode(ext.Manifest.RunMode)
			if st.Config != nil {
				secretSet := map[string]struct{}{}
				for _, k := range spec.SecretConfigKeys {
					secretSet[k] = struct{}{}
				}
				clean := make(map[string]any, len(st.Config))
				for k, v := range st.Config {
					if _, isSecret := secretSet[k]; isSecret {
						continue
					}
					clean[k] = v
				}
				stateView.Config = clean
			}
		}
	}
	if stateView.EffectiveRunMode == "" {
		if ext.Manifest.RunMode == wsext.RunModeOnDemand {
			stateView.EffectiveRunMode = wsext.RunModeOnDemand
		} else {
			stateView.EffectiveRunMode = wsext.RunModeBackground
		}
	}

	authStatus := wscred.ExtensionPluginAuthStatus{PluginID: ext.ID}
	if credStore := d.extensionCredStore(); credStore != nil {
		if st, err := credStore.ExtensionPluginAuthStatus(ext.ID); err == nil {
			authStatus = st
		}
	}
	if authStatus.ConfigSecrets == nil {
		authStatus.ConfigSecrets = []wscred.ExtensionPluginSecretStatus{}
	}

	localDir := ""
	if ext.LocalDev {
		localDir = ext.Dir
	}
	return extensionItemView{
		LocalDev:         ext.LocalDev,
		LocalDir:         localDir,
		LocalError:       ext.LocalError,
		ID:               ext.ID,
		Manifest:         ext.Manifest,
		Receipt:          ext.Receipt,
		TrustValid:       spec.TrustConsentValid,
		State:            stateView,
		Auth:             authStatus,
		Runtime:          runtimeSnap,
		OAuthCallbackURL: fmt.Sprintf("http://127.0.0.1:%d/api/ext/%s/oauth/callback", d.endpoint.Port, ext.ID),
	}
}

func (d *Daemon) buildShadowedLocalItemView(ext InstalledExtension) extensionItemView {
	return extensionItemView{
		ID: ext.ID, Manifest: ext.Manifest, LocalDev: true, LocalDir: ext.Dir, LocalError: ext.LocalError,
		State:            extensionStateView{EffectiveRunMode: wsext.RunModeBackground, Config: map[string]any{}},
		Auth:             wscred.ExtensionPluginAuthStatus{PluginID: ext.ID, ConfigSecrets: []wscred.ExtensionPluginSecretStatus{}},
		Runtime:          wsext.PluginSnapshot{PluginID: ext.ID},
		OAuthCallbackURL: fmt.Sprintf("http://127.0.0.1:%d/api/ext/%s/oauth/callback", d.endpoint.Port, ext.ID),
	}
}

func (d *Daemon) handleExtensionLocalInspect(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	out, err := d.extensions.InspectLocal(d.companionOptions(), req.Path)
	if err != nil {
		companionOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (d *Daemon) lockExtLifecycle(op string) func() {
	if fn := d.extTestBeforeLifecycleLock; fn != nil {
		fn(op)
	}
	d.extLifecycleMu.Lock()
	return d.extLifecycleMu.Unlock
}

func (d *Daemon) handleExtensionLocalRegister(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	var req struct {
		Path                   string `json:"path"`
		TrustConsent           bool   `json:"trust_consent"`
		ExpectedManifestSHA256 string `json:"expected_manifest_sha256"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	unlock := d.lockExtLifecycle("local_register")
	defer unlock()
	ext, alreadyRegistered, err := d.extensions.RegisterLocal(d.companionOptions(), req.Path, req.TrustConsent, req.ExpectedManifestSHA256)
	if err != nil {
		companionOperationError(w, err)
		return
	}
	d.rememberExtChatPlugin(ext.ID, ext.Manifest.Name)
	d.refreshCatalogIfInitialized()
	if alreadyRegistered {
		d.extPanels.revokePlugin(ext.ID)
	}
	spec := ToExtensionPluginSpec(ext)
	var runtimeSnap wsext.PluginSnapshot
	if d.extSupervisor != nil {
		if _, exists := d.extSupervisor.Snapshot(ext.ID); exists {
			runtimeSnap, _ = d.extSupervisor.OnUpgrade(r.Context(), spec)
		} else if snap, err := d.extSupervisor.Register(spec, false); err == nil {
			runtimeSnap = snap
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"registered": true, "extension": d.buildExtensionItemView(ext, spec, runtimeSnap)})
}

func (d *Daemon) handleExtensionLocalUnregister(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	unlock := d.lockExtLifecycle("local_unregister")
	defer unlock()
	opts := d.companionOptions()
	shadowed, err := d.extensions.UnregisterLocal(opts, req.ID)
	if err != nil {
		companionOperationError(w, err)
		return
	}
	d.refreshCatalogIfInitialized()
	if fn := d.extTestAfterLocalUnregister; fn != nil {
		fn(req.ID)
	}
	if shadowed {
		writeJSON(w, http.StatusOK, map[string]any{"unregistered": true, "id": req.ID})
		return
	}
	if d.extSupervisor != nil {
		_, _ = d.extSupervisor.SetEnabled(r.Context(), req.ID, false)
	}
	d.extPanels.revokePlugin(req.ID)
	if d.extSupervisor != nil {
		err = d.extSupervisor.OnUninstall(r.Context(), req.ID)
	} else {
		err = wsext.RemovePluginState(opts, req.ID)
		if err == nil {
			err = d.extensions.removePluginCredentials(opts, req.ID)
		}
	}
	if err != nil {
		companionOperationError(w, err)
		return
	}
	d.forgetExtChatPlugin(req.ID)
	writeJSON(w, http.StatusOK, map[string]any{"unregistered": true, "id": req.ID})
}

func (d *Daemon) findInstalledExtension(id string) (InstalledExtension, bool) {
	installed, _ := d.extensions.Scan(d.companionOptions())
	for _, ext := range installed {
		if ext.ID == id {
			return ext, true
		}
	}
	return InstalledExtension{}, false
}

type extensionSourceActionRequest struct {
	Source       string   `json:"source"`
	IDs          []string `json:"ids,omitempty"`
	TrustConsent bool     `json:"trust_consent,omitempty"`
}

func (d *Daemon) extensionSourceGate(w http.ResponseWriter, r *http.Request) (extensionSourceActionRequest, bool) {
	var req extensionSourceActionRequest
	if !companionTrustedPost(w, r) {
		return req, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return req, false
	}
	req.Source = strings.TrimSpace(req.Source)
	if problem, listed := extensionSourceProblem(d.extensionSourcesRaw(), req.Source); problem != "" {
		companionWriteError(w, http.StatusBadRequest, "this source cannot be used: "+problem)
		return req, false
	} else if !listed {
		companionWriteError(w, http.StatusBadRequest, "add the source to dashboard.extension_sources first")
		return req, false
	}
	return req, true
}

func (d *Daemon) extensionSourcePlan(ctx context.Context, source string, useCache bool) (ExtensionInstallPlan, int, *ExtensionListing) {
	token := ""
	if credStore := d.extensionCredStore(); credStore != nil {
		if sec, ok, err := credStore.ExtensionSourceToken(source); err == nil && ok {
			token = sec.Reveal()
		}
	}

	now := time.Now()
	var bundle *extensionSourceBundle
	cached := false
	if useCache {
		bundle, cached = d.extSources.peek(source, now)
	}
	if !cached {
		fetched, err := d.extFetch.fetchSource(ctx, source, token)
		if err != nil {
			packErr := companionAsPackError(err, "")
			return ExtensionInstallPlan{}, http.StatusBadGateway, &ExtensionListing{
				Source:     source,
				Extensions: []ExtensionListingItem{},
				Errors:     []companionPackError{packErr},
			}
		}
		fetched.Retain() // Pin before publishing: replacement can close it immediately.
		d.extSources.put(fetched, now)
		bundle = fetched
	}

	external := func(entry ExtensionMarketplaceEntry, inflate *companionInflate) (*companionArchive, error) {
		return d.extFetch.fetchExternalExtensionZip(ctx, bundle.sourceURL, entry, token, inflate)
	}
	return ExtensionInstallPlan{
		sourceBundle: bundle,
		Archive:      bundle.archive,
		CloneDir:     bundle.cloneDir,
		Inflate:      newCompanionInflate(),
		Market:       bundle.market,
		Origin:       bundle.origin,
		External:     external,
	}, 0, nil
}

func (d *Daemon) handleExtensionSourceFetch(w http.ResponseWriter, r *http.Request) {
	req, ok := d.extensionSourceGate(w, r)
	if !ok {
		return
	}
	plan, status, failure := d.extensionSourcePlan(r.Context(), req.Source, false)
	if failure != nil {
		writeJSON(w, status, ExtensionInstallResult{Listing: *failure})
		return
	}
	result, err := d.extensions.Install(d.companionOptions(), plan, ExtensionInstallOptions{DryRun: true})
	if err != nil {
		companionOperationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (d *Daemon) handleExtensionSourceInstall(w http.ResponseWriter, r *http.Request) {
	req, ok := d.extensionSourceGate(w, r)
	if !ok {
		return
	}
	ids, ok := extensionSelectedIDs(w, req.IDs)
	if !ok {
		return
	}
	plan, status, failure := d.extensionSourcePlan(r.Context(), req.Source, true)
	if failure != nil {
		writeJSON(w, status, ExtensionInstallResult{Listing: *failure})
		return
	}
	unlock := d.lockExtLifecycle("source_install")
	defer unlock()
	result, err := d.extensions.Install(d.companionOptions(), plan, ExtensionInstallOptions{
		IDs:          ids,
		DryRun:       false,
		TrustConsent: req.TrustConsent,
	})
	if err != nil {
		companionOperationError(w, err)
		return
	}

	installedSet := map[string]bool{}
	consentRefused := false
	for _, item := range result.Listing.Extensions {
		if item.Installed {
			installedSet[item.ID] = true
		}
		if item.Error != nil && (strings.Contains(item.Error.Message, "trust_consent")) {
			consentRefused = true
		}
	}

	for _, ext := range result.Installed {
		if installedSet[ext.ID] {
			d.rememberExtChatPlugin(ext.ID, ext.Manifest.Name)
		}
	}
	if d.extSupervisor != nil && len(installedSet) > 0 {
		for _, ext := range result.Installed {
			if !installedSet[ext.ID] {
				continue
			}
			d.extPanels.revokePlugin(ext.ID)
			spec := ToExtensionPluginSpec(ext)
			if _, exists := d.extSupervisor.Snapshot(ext.ID); exists {
				_, _ = d.extSupervisor.OnUpgrade(r.Context(), spec)
			} else {
				_, _ = d.extSupervisor.Register(spec, false)
			}
		}
	}

	if len(installedSet) > 0 {
		d.refreshCatalogIfInitialized()
	}
	if len(installedSet) == 0 && consentRefused {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   errExtensionTrustConsentRequired.Error(),
			"listing": result.Listing,
		})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func extensionSelectedIDs(w http.ResponseWriter, raw []string) ([]string, bool) {
	var ids []string
	seen := map[string]bool{}
	for _, id := range raw {
		if validExtensionID(id) != nil {
			companionWriteError(w, http.StatusBadRequest, "a selected extension ID is not valid")
			return nil, false
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		companionWriteError(w, http.StatusBadRequest, "select at least one extension to install")
		return nil, false
	}
	return ids, true
}

func (d *Daemon) handleExtensionSourceToken(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	credStore := d.extensionCredStore()
	if credStore == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "credential store is unavailable")
		return
	}
	var req struct {
		Source string `json:"source"`
		Token  string `json:"token"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	req.Source = strings.TrimSpace(req.Source)
	if req.Source == "" {
		companionWriteError(w, http.StatusBadRequest, "source URL is required")
		return
	}
	if strings.TrimSpace(req.Token) == "" {
		if _, err := credStore.RemoveExtensionSourceToken(req.Source); err != nil {
			companionWriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, wscred.ExtensionSourceTokenStatus{
			SourceURL:  req.Source,
			Configured: false,
		})
		return
	}
	if _, err := credStore.SetExtensionSourceToken(req.Source, wscred.NewSecret(req.Token)); err != nil {
		companionWriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	list, _ := credStore.ExtensionSourceTokenStatuses()
	for _, st := range list {
		if st.SourceURL == req.Source {
			writeJSON(w, http.StatusOK, st)
			return
		}
	}
	writeJSON(w, http.StatusOK, wscred.ExtensionSourceTokenStatus{
		SourceURL:  req.Source,
		Configured: true,
	})
}

func (d *Daemon) extensionPathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if validExtensionID(id) != nil {
		companionWriteError(w, http.StatusNotFound, "extension not found")
		return "", false
	}
	return id, true
}

func (d *Daemon) applyExtensionEnabled(ctx context.Context, id string, enabled bool) (wsext.PluginSnapshot, error) {
	op := "disable"
	if enabled {
		op = "enable"
	}
	unlock := d.lockExtLifecycle(op)
	defer unlock()

	if enabled {
		if ext, found := d.findInstalledExtension(id); found && ext.LocalDev {
			manifest, spec, err := d.extensions.RefreshLocalSpec(d.companionOptions(), id)
			if err != nil {
				return wsext.PluginSnapshot{}, err
			}
			if !spec.TrustConsentValid {
				return wsext.PluginSnapshot{}, wsext.ErrTrustConsentRequired
			}
			if curSnap, exists := d.extSupervisor.Snapshot(id); !exists {
				_, err = d.extSupervisor.Register(spec, false)
			} else if !curSnap.Enabled {
				_, err = d.extSupervisor.OnUpgrade(ctx, spec)
			}
			if err != nil {
				return wsext.PluginSnapshot{}, err
			}
			d.rememberExtChatPlugin(id, manifest.Name)
		}
	}
	snap, err := d.extSupervisor.SetEnabled(ctx, id, enabled)
	if err != nil {
		return wsext.PluginSnapshot{}, err
	}
	if !enabled {
		d.extPanels.revokePlugin(id)
	}
	return snap, nil
}

func (d *Daemon) handleExtensionEnable(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	snap, err := d.applyExtensionEnabled(r.Context(), id, req.Enabled)
	if err != nil {
		extensionSupervisorError(w, err)
		return
	}
	// Release d.extLifecycleMu before WaitRunning so slow adapter startup
	// cannot block concurrent register/unregister/uninstall operations.
	if req.Enabled && snap.RunMode == wsext.RunModeBackground {
		if fn := d.extTestBeforeEnableWait; fn != nil {
			fn(id)
		}
		waitCtx, cancel := context.WithTimeout(r.Context(), extensionEnableWaitMax)
		_ = d.extSupervisor.WaitRunning(waitCtx, id)
		cancel()
		if updated, ok := d.extSupervisor.Snapshot(id); ok {
			snap = updated
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtime": snap})
}

func (d *Daemon) handleExtensionRunMode(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	var req struct {
		RunMode string `json:"run_mode"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	snap, err := d.extSupervisor.SetRunMode(r.Context(), id, req.RunMode)
	if err != nil {
		extensionSupervisorError(w, err)
		return
	}
	if snap.Enabled && snap.RunMode == wsext.RunModeBackground && !snap.Running {
		waitCtx, cancel := context.WithTimeout(r.Context(), extensionEnableWaitMax)
		_ = d.extSupervisor.WaitRunning(waitCtx, id)
		cancel()
		if updated, ok := d.extSupervisor.Snapshot(id); ok {
			snap = updated
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtime": snap})
}

func (d *Daemon) handleExtensionRestart(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	if ext, found := d.findInstalledExtension(id); found && ext.LocalDev {
		d.extPanels.revokePlugin(id)
	}
	snap, err := d.extSupervisor.Restart(r.Context(), id)
	if err != nil {
		extensionSupervisorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtime": snap})
}

func (d *Daemon) handleExtensionUninstall(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	unlock := d.lockExtLifecycle("uninstall")
	defer unlock()
	// Stop any running adapter process first so locked files on Windows can be
	// removed cleanly, without destroying persisted credentials/cache until the
	// directory removal itself succeeds.
	if d.extSupervisor != nil {
		_, _ = d.extSupervisor.SetEnabled(r.Context(), id, false)
	}
	d.extPanels.revokePlugin(id)
	if err := d.extensions.Uninstall(d.companionOptions(), id); err != nil {
		companionOperationError(w, err)
		return
	}
	d.refreshCatalogIfInitialized()
	d.forgetExtChatPlugin(id)
	if d.extSupervisor != nil {
		if err := d.extSupervisor.OnUninstall(r.Context(), id); err != nil {
			companionWriteError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"uninstalled": true, "id": id})
}

func (d *Daemon) handleExtensionConfig(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	ext, found := d.findInstalledExtension(id)
	if !found {
		companionWriteError(w, http.StatusNotFound, "extension not found")
		return
	}
	var req struct {
		Config       map[string]any    `json:"config"`
		Secrets      map[string]string `json:"secrets"`
		ClearSecrets []string          `json:"clear_secrets"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}

	releaseConfig := d.extSupervisor.LockConfigUpdate(id)
	defer releaseConfig()
	if req.Config != nil {
		if _, err := d.extSupervisor.SetConfig(id, req.Config); err != nil {
			extensionSupervisorError(w, err)
			return
		}
	}

	if len(req.Secrets) > 0 || len(req.ClearSecrets) > 0 {
		spec := ToExtensionPluginSpec(ext)
		allowedSecrets := make(map[string]struct{}, len(spec.SecretConfigKeys))
		for _, k := range spec.SecretConfigKeys {
			allowedSecrets[k] = struct{}{}
		}
		for _, k := range req.ClearSecrets {
			if _, ok := allowedSecrets[k]; !ok {
				companionWriteError(w, http.StatusBadRequest, "undeclared secret config key: "+k)
				return
			}
		}
		for k := range req.Secrets {
			if _, ok := allowedSecrets[k]; !ok {
				companionWriteError(w, http.StatusBadRequest, "undeclared secret config key: "+k)
				return
			}
		}
		credStore := d.extensionCredStore()
		if credStore == nil {
			companionWriteError(w, http.StatusServiceUnavailable, "credential store is unavailable")
			return
		}
		for _, k := range req.ClearSecrets {
			if _, err := credStore.RemoveExtensionPluginConfigSecret(id, k); err != nil {
				companionWriteError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		for k, v := range req.Secrets {
			if v == "" {
				continue
			}
			if _, err := credStore.SetExtensionPluginConfigSecret(id, k, wscred.NewSecret(v)); err != nil {
				companionWriteError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}

	changedKeys := make([]string, 0, len(req.Config))
	secretKeys := make(map[string]struct{})
	for k := range req.Secrets {
		secretKeys[k] = struct{}{}
	}
	for _, k := range req.ClearSecrets {
		secretKeys[k] = struct{}{}
	}
	for k := range req.Config {
		if !slices.Contains(ToExtensionPluginSpec(ext).SecretConfigKeys, k) {
			changedKeys = append(changedKeys, k)
		}
	}
	changedSecretKeys := make([]string, 0, len(secretKeys))
	for k := range secretKeys {
		changedSecretKeys = append(changedSecretKeys, k)
	}
	sort.Strings(changedKeys)
	sort.Strings(changedSecretKeys)
	outcome := d.extSupervisor.NotifyConfigUpdated(r.Context(), id, changedKeys, changedSecretKeys)
	snap, _ := d.extSupervisor.Snapshot(id)
	view := d.buildExtensionItemView(ext, ToExtensionPluginSpec(ext), snap)
	writeJSON(w, http.StatusOK, map[string]any{
		"config_apply": outcome,
		"state":        view.State,
		"auth":         view.Auth,
		"runtime":      view.Runtime,
	})
}

func (d *Daemon) handleExtensionTestConnection(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	res, err := d.extSupervisor.TestConnection(r.Context(), id)
	if err != nil {
		extensionSupervisorError(w, err)
		return
	}
	snap, _ := d.extSupervisor.Snapshot(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"result":  res,
		"runtime": snap,
	})
}

func (d *Daemon) handleExtensionAuthSubmit(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	var req struct {
		ChallengeID string            `json:"challenge_id"`
		Action      string            `json:"action"`
		Values      map[string]string `json:"values"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return
	}
	if req.Action == wsext.AuthActionCancel {
		if err := d.extSupervisor.CancelAuth(r.Context(), id, req.ChallengeID); err != nil {
			extensionSupervisorError(w, err)
			return
		}
		snap, _ := d.extSupervisor.Snapshot(id)
		writeJSON(w, http.StatusOK, map[string]any{
			"cancelled": true,
			"runtime":   snap,
		})
		return
	}
	res, err := d.extSupervisor.SubmitAuth(r.Context(), id, req.ChallengeID, req.Values)
	if err != nil {
		extensionSupervisorError(w, err)
		return
	}
	snap, _ := d.extSupervisor.Snapshot(id)
	writeJSON(w, http.StatusOK, map[string]any{
		"result":  res,
		"runtime": snap,
	})
}

func (d *Daemon) handleExtensionWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if !companionTrustedPost(w, r) {
		return
	}
	id, ok := d.extensionPathID(w, r)
	if !ok {
		return
	}
	if d.extSupervisor == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "extension supervisor is unavailable")
		return
	}
	spec, found := d.extSupervisor.PluginSpec(id)
	if !found {
		companionWriteError(w, http.StatusNotFound, "extension not found")
		return
	}
	if !spec.WebhookIngress {
		companionWriteError(w, http.StatusForbidden, "this extension does not declare webhook_ingress")
		return
	}
	credStore := d.extensionCredStore()
	if credStore == nil {
		companionWriteError(w, http.StatusServiceUnavailable, "credential store is unavailable")
		return
	}
	var req struct {
		Action string `json:"action"` // "ensure" | "rotate"
	}
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, extensionAPIReadLimit))
	if len(raw) > 0 {
		if json.Unmarshal(raw, &req) != nil {
			companionWriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
			return
		}
	}
	var (
		sec wscred.Secret
		err error
	)
	switch req.Action {
	case "rotate":
		sec, err = credStore.RotateExtensionPluginWebhookSecret(id)
	case "", "ensure":
		sec, _, err = credStore.EnsureExtensionPluginWebhookSecret(id)
	default:
		companionWriteError(w, http.StatusBadRequest, "action must be ensure or rotate")
		return
	}
	if err != nil {
		companionWriteError(w, http.StatusInternalServerError, err.Error())
		return
	}
	revealed := sec.Reveal()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":      revealed,
		"webhook_url": fmt.Sprintf("http://127.0.0.1:%d/api/ext/%s/webhook/%s/", d.endpoint.Port, id, revealed),
	})
}

// handleExtensionBlobServe serves a committed Type 5 blob belonging to {id}
// (for example, a re-auth challenge_asset_blob_id image per (31)). Only safe
// raster images are served inline; all other types are forced to attachment
// with a sandbox CSP and nosniff header.
func (d *Daemon) handleExtensionBlobServe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if !localViewer(r) {
		http.NotFound(w, r)
		return
	}
	if !companionReadMethod(w, r) {
		return
	}
	if d.extBlobs == nil {
		http.NotFound(w, r)
		return
	}
	d.serveExtensionBlob(w, r, r.PathValue("id"), r.PathValue("blob_id"), false)
}

func (d *Daemon) serveExtensionBlob(w http.ResponseWriter, r *http.Request, id, blobID string, download bool) {
	meta, path, err := d.extBlobs.OpenBlob(r.Context(), id, blobID)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	serveExtensionBlobContent(w, r, meta, path, download)
}

func serveExtensionBlobContent(w http.ResponseWriter, r *http.Request, meta wsext.BlobMeta, path string, download bool) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	contentType := safeInlineBlobImageMIME(meta.Mime)
	if contentType == "" || download {
		contentType = "application/octet-stream"
		w.Header().Set("Content-Disposition", "attachment")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, f)
	}
}

func safeInlineBlobImageMIME(mime string) string {
	base := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	switch base {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return base
	default:
		return ""
	}
}

func extensionSupervisorError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, wsext.ErrPluginSpecInvalid):
		companionWriteError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, wsext.ErrPluginNotFound):
		companionWriteError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, wsext.ErrPluginDisabled), errors.Is(err, wsext.ErrTrustConsentRequired):
		companionWriteError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, wsext.ErrChallengeMismatch), errors.Is(err, wsext.ErrNoActiveChallenge):
		companionWriteError(w, http.StatusConflict, err.Error())
	default:
		companionWriteError(w, http.StatusBadRequest, err.Error())
	}
}
