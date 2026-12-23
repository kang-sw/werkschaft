/* Settings -> Extensions source management, marketplace listings, local-dev
 * registration card, and trust-consent dialogs. Split from
 * dashboard-settings-extensions.js; paired with
 * dashboard-settings-extensions-state.js. */
(function () {
  "use strict";

  function create(ext) {
    var el = ext.el;
    var button = ext.button;
    var append = ext.append;
    var tr = ext.tr;
    var state = ext.state;

    function renderSourcesCard(overview) {
      var card = el("section", "ext-card");
      card.setAttribute("data-ext-sources-card", "");
      var head = append(
        el("div", "ext-card-head"),
        append(
          el("div", "ext-card-head-left"),
          el("h3", "ext-card-title", tr("js.settings.extensions.sources.title"))
        ),
        append(
          el("div", "ext-card-head-right"),
          el("span", "ext-card-meta", tr("js.settings.extensions.sources.count", (overview.sources || []).length))
        )
      );

      var body = el("div", "ext-card-body");
      var sources = overview.sources || [];

      if (sources.length === 0) {
        body.append(append(
          el("div", "ext-empty"),
          el("strong", "", tr("js.settings.extensions.sources.empty_title")),
          el("span", "", tr("js.settings.extensions.sources.empty_desc"))
        ));
      }

      // Add source input row
      var addInput = el("input", "ext-input");
      addInput.type = "url";
      addInput.placeholder = tr("js.settings.extensions.sources.placeholder");
      addInput.setAttribute("data-ext-source-input", "");
      addInput.setAttribute("aria-label", tr("js.settings.extensions.sources.placeholder"));

      var addBtn = button("ext-btn primary", tr("js.settings.extensions.sources.add"), async function () {
        var next = addInput.value.trim();
        if (!next) return;
        addBtn.disabled = true;
        try {
          var existing = sources.map(function (s) { return s.url; });
          if (!existing.includes(next)) existing.push(next);
          await ext.saveSourceList(existing);
          ext.setNotice("ok", tr("js.settings.extensions.sources.added"));
        } catch (err) {
          ext.setNotice("err", err.message || tr("js.settings.extensions.sources.save_failed"));
        } finally {
          addBtn.disabled = false;
          ext.render();
        }
      });
      addBtn.setAttribute("data-ext-source-add", "");
      body.append(append(el("div", "ext-form-row"), addInput, addBtn));

      if (sources.length > 0) {
        var list = el("div", "ext-list");
        sources.forEach(function (src) {
          var row = el("div", "ext-source-row");
          row.setAttribute("data-ext-source-row", src.url);

          var urlSpan = el("span", "ext-row-url", src.url);
          var actions = el("div", "ext-row-actions");

          if (src.token_configured) {
            actions.append(el("span", "ext-badge connected", tr("js.settings.extensions.sources.token_set")));
          }

          var tokenBtn = button("ext-btn", tr("js.settings.extensions.sources.token_btn"), function () {
            if (state.tokenEditors.has(src.url)) state.tokenEditors.delete(src.url);
            else state.tokenEditors.add(src.url);
            ext.render();
          });
          tokenBtn.setAttribute("data-ext-source-token-toggle", src.url);
          actions.append(tokenBtn);

          var browseKey = "fetch:" + src.url;
          var browseBtn = button("ext-btn primary",
            state.busy.has(browseKey) ? tr("js.settings.extensions.sources.browsing") : tr("js.settings.extensions.sources.browse"),
            async function () {
              state.busy.add(browseKey);
              state.pendingConsent = null;
              ext.render();
              try {
                var res = await ext.api("/api/extensions/sources/fetch", {source: src.url});
                if (res && res.listing) state.listings.set(src.url, res.listing);
                ext.setNotice("", "");
              } catch (err) {
                if (err.data && err.data.listing) state.listings.set(src.url, err.data.listing);
                ext.setNotice("err", err.message || tr("js.settings.extensions.sources.fetch_failed"));
              } finally {
                state.busy.delete(browseKey);
                ext.render();
              }
            }
          );
          browseBtn.disabled = !!src.error || state.busy.has(browseKey);
          browseBtn.setAttribute("data-ext-source-browse", src.url);
          actions.append(browseBtn);

          var rmBtn = button("ext-btn danger", tr("js.settings.extensions.sources.remove"), async function () {
            rmBtn.disabled = true;
            try {
              var kept = sources.map(function (s) { return s.url; }).filter(function (u) { return u !== src.url; });
              state.listings.delete(src.url);
              await ext.saveSourceList(kept);
              ext.setNotice("ok", tr("js.settings.extensions.sources.removed"));
            } catch (err) {
              ext.setNotice("err", err.message || tr("js.settings.extensions.sources.save_failed"));
            } finally {
              ext.render();
            }
          });
          rmBtn.setAttribute("data-ext-source-remove", src.url);
          actions.append(rmBtn);

          row.append(append(el("div", "ext-row-top"), urlSpan, actions));

          if (src.error) {
            row.append(el("div", "ext-banner err", src.error));
          }

          if (state.tokenEditors.has(src.url)) {
            var tokInput = el("input", "ext-input");
            tokInput.type = "password";
            tokInput.autocomplete = "off";
            tokInput.placeholder = src.token_configured
              ? tr("js.settings.extensions.sources.token_replace_placeholder")
              : tr("js.settings.extensions.sources.token_placeholder");
            tokInput.setAttribute("data-ext-source-token-input", src.url);

            var saveTok = button("ext-btn primary", tr("js.settings.extensions.save"), async function () {
              var val = tokInput.value.trim();
              if (!val) return;
              saveTok.disabled = true;
              try {
                await ext.api("/api/extensions/sources/token", {source: src.url, token: val});
                tokInput.value = "";
                state.tokenEditors.delete(src.url);
                ext.setNotice("ok", tr("js.settings.extensions.sources.token_saved"));
                await ext.refresh();
              } catch (err) {
                ext.setNotice("err", err.message || tr("js.settings.extensions.sources.token_failed"));
                ext.render();
              }
            });

            var clearTok = button("ext-btn danger", tr("js.settings.extensions.clear"), async function () {
              clearTok.disabled = true;
              try {
                await ext.api("/api/extensions/sources/token", {source: src.url, token: ""});
                state.tokenEditors.delete(src.url);
                ext.setNotice("ok", tr("js.settings.extensions.sources.token_cleared"));
                await ext.refresh();
              } catch (err) {
                ext.setNotice("err", err.message || tr("js.settings.extensions.sources.token_failed"));
                ext.render();
              }
            });
            clearTok.hidden = !src.token_configured;

            row.append(append(el("div", "ext-form-row"), tokInput, saveTok, clearTok));
          }

          var listing = state.listings.get(src.url);
          if (listing) {
            row.append(renderListing(src.url, listing));
          }
          list.append(row);
        });
        body.append(list);
      }

      return append(card, head, body);
    }

    function renderListing(sourceURL, listing) {
      var box = el("div", "ext-list");
      box.setAttribute("data-ext-listing", sourceURL);

      if (listing.errors && listing.errors.length) {
        listing.errors.forEach(function (e) {
          box.append(el("div", "ext-banner err", e.message || tr("js.settings.extensions.sources.fetch_failed")));
        });
      }

      var entries = listing.extensions || [];
      if (!entries.length) {
        box.append(el("div", "ext-empty", tr("js.settings.extensions.listing.empty")));
        return box;
      }

      entries.forEach(function (item) {
        var row = el("div", "ext-listing-row");
        row.setAttribute("data-ext-listing-item", item.id);

        var title = append(
          el("div", "ext-card-head-left"),
          el("strong", "", item.name || item.id),
          el("span", "ext-card-meta", item.id + " · v" + (item.version || "?")),
          item.runtime ? el("span", "ext-badge", item.runtime) : el("span", "")
        );

        var actionLabel = item.status === "update"
          ? tr("js.settings.extensions.listing.update")
          : item.status === "installed"
            ? tr("js.settings.extensions.listing.reinstall")
            : tr("js.settings.extensions.listing.install");
        var installBtn = button("ext-btn primary", actionLabel, function () {
          state.pendingConsent = {source: sourceURL, item: item};
          ext.render();
        });
        installBtn.setAttribute("data-ext-install-btn", item.id);

        row.append(append(el("div", "ext-row-top"), title, installBtn));
        if (item.description) row.append(el("div", "ext-field-desc", item.description));
        if (item.error && item.error.message) row.append(el("div", "ext-banner err", item.error.message));

        if (state.pendingConsent && state.pendingConsent.source === sourceURL && state.pendingConsent.item.id === item.id) {
          row.append(renderTrustConsentDialog(sourceURL, item));
        }

        box.append(row);
      });
      return box;
    }

    function renderTrustConsentDialog(sourceURL, item) {
      var dlg = el("div", "ext-consent");
      dlg.setAttribute("role", "dialog");
      dlg.setAttribute("data-ext-consent-dialog", item.id);

      var entryDesc = item.entrypoint ||
        (Array.isArray(item.command) && item.command.length ? item.command.join(" ") : item.url || "—");

      var dl = el("dl", "ext-consent-grid");
      append(dl,
        el("dt", "", tr("js.settings.extensions.consent.id")), el("dd", "", item.id),
        el("dt", "", tr("js.settings.extensions.consent.source")), el("dd", "", sourceURL),
        el("dt", "", tr("js.settings.extensions.consent.runtime")), el("dd", "", item.runtime || "—"),
        el("dt", "", tr("js.settings.extensions.consent.entry")), el("dd", "", entryDesc)
      );

      var installKey = "install:" + item.id;
      var confirmBtn = button("ext-btn primary",
        state.busy.has(installKey) ? tr("js.settings.extensions.consent.installing") : tr("js.settings.extensions.consent.confirm"),
        async function () {
          state.busy.add(installKey);
          ext.render();
          try {
            await ext.api("/api/extensions/sources/install", {
              source: sourceURL,
              ids: [item.id],
              trust_consent: true
            });
            state.pendingConsent = null;
            ext.setNotice("ok", tr("js.settings.extensions.consent.installed", item.id));
            await ext.refresh();
          } catch (err) {
            ext.setNotice("err", err.message || tr("js.settings.extensions.consent.failed"));
          } finally {
            state.busy.delete(installKey);
            ext.render();
          }
        }
      );
      confirmBtn.disabled = state.busy.has(installKey);
      confirmBtn.setAttribute("data-ext-consent-confirm", item.id);

      var cancelBtn = button("ext-btn", tr("js.settings.extensions.cancel"), function () {
        state.pendingConsent = null;
        ext.render();
      });
      cancelBtn.setAttribute("data-ext-consent-cancel", item.id);

      return append(
        dlg,
        el("h4", "ext-consent-title", tr("js.settings.extensions.consent.title")),
        el("div", "ext-field-desc", tr("js.settings.extensions.consent.warning")),
        dl,
        append(el("div", "ext-row-actions"), confirmBtn, cancelBtn)
      );
    }

    function renderLocalTrustConsentDialog(pending) {
      var inspect = (pending && pending.inspect) || {};
      var manifest = inspect.manifest || {};
      var id = manifest.id || "";

      var dlg = el("div", "ext-consent");
      dlg.setAttribute("role", "dialog");
      dlg.setAttribute("data-ext-local-consent-dialog", id);

      var entryDesc = manifest.entrypoint ||
        (Array.isArray(manifest.command) && manifest.command.length ? manifest.command.join(" ") : "—");

      var dl = el("dl", "ext-consent-grid");
      append(dl,
        el("dt", "", tr("js.settings.extensions.consent.id")), el("dd", "", id || "—"),
        el("dt", "", tr("js.settings.extensions.local.dir_label")), el("dd", "", inspect.path || "—"),
        el("dt", "", tr("js.settings.extensions.consent.runtime")), el("dd", "", manifest.runtime || "—"),
        el("dt", "", tr("js.settings.extensions.consent.entry")), el("dd", "", entryDesc)
      );

      var regKey = "local-register:" + id;
      var confirmBtn = button("ext-btn primary",
        state.busy.has(regKey) ? tr("js.settings.extensions.local.registering") : tr("js.settings.extensions.local.consent_confirm"),
        async function () {
          state.busy.add(regKey);
          ext.render();
          try {
            await ext.api("/api/extensions/local/register", {
              path: inspect.path,
              trust_consent: true,
              expected_manifest_sha256: inspect.manifest_sha256
            });
            state.pendingLocalConsent = null;
            if (pending.target === "new") state.localPath = "";
            ext.setNotice("ok", tr("js.settings.extensions.local.registered", id));
            await ext.refresh();
          } catch (err) {
            ext.setNotice("err", (err && err.message) || tr("js.settings.extensions.local.register_failed"));
          } finally {
            state.busy.delete(regKey);
            ext.render();
          }
        }
      );
      confirmBtn.disabled = state.busy.has(regKey);
      confirmBtn.setAttribute("data-ext-local-consent-confirm", id);

      var cancelBtn = button("ext-btn", tr("js.settings.extensions.cancel"), function () {
        state.pendingLocalConsent = null;
        ext.render();
      });
      cancelBtn.setAttribute("data-ext-local-consent-cancel", id);

      return append(
        dlg,
        el("h4", "ext-consent-title", tr("js.settings.extensions.consent.title")),
        el("div", "ext-field-desc", tr("js.settings.extensions.consent.warning")),
        dl,
        el("div", "ext-field-desc", tr("js.settings.extensions.local.unregister_safe_note")),
        append(el("div", "ext-row-actions"), confirmBtn, cancelBtn)
      );
    }

    function renderLocalDevCard() {
      var card = el("section", "ext-card");
      card.setAttribute("data-ext-local-card", "");
      var head = append(
        el("div", "ext-card-head"),
        append(
          el("div", "ext-card-head-left"),
          el("h3", "ext-card-title", tr("js.settings.extensions.local.title"))
        )
      );

      var body = el("div", "ext-card-body");
      body.append(el("div", "ext-field-desc", tr("js.settings.extensions.local.desc")));

      var pathInput = el("input", "ext-input");
      pathInput.type = "text";
      pathInput.value = state.localPath || "";
      pathInput.placeholder = tr("js.settings.extensions.local.placeholder");
      pathInput.setAttribute("data-ext-local-path-input", "");
      pathInput.setAttribute("aria-label", tr("js.settings.extensions.local.placeholder"));
      pathInput.addEventListener("input", function () {
        state.localPath = pathInput.value;
      });

      var inspectKey = "local-inspect:new";
      var inspectBtn = button("ext-btn primary",
        state.busy.has(inspectKey) ? tr("js.settings.extensions.local.inspecting") : tr("js.settings.extensions.local.inspect"),
        async function () {
          var nextPath = (pathInput.value || "").trim();
          state.localPath = pathInput.value || "";
          if (!nextPath) return;
          state.busy.add(inspectKey);
          ext.render();
          try {
            var res = await ext.api("/api/extensions/local/inspect", {path: nextPath});
            state.pendingLocalConsent = {target: "new", inspect: res};
            ext.setNotice("", "");
          } catch (err) {
            state.pendingLocalConsent = null;
            ext.setNotice("err", (err && err.message) || tr("js.settings.extensions.local.inspect_failed"));
          } finally {
            state.busy.delete(inspectKey);
            ext.render();
          }
        }
      );
      inspectBtn.disabled = state.busy.has(inspectKey);
      inspectBtn.setAttribute("data-ext-local-inspect", "");

      body.append(append(el("div", "ext-form-row"), pathInput, inspectBtn));

      if (state.pendingLocalConsent && state.pendingLocalConsent.target === "new") {
        body.append(renderLocalTrustConsentDialog(state.pendingLocalConsent));
      }

      return append(card, head, body);
    }

    return {
      renderSourcesCard: renderSourcesCard,
      renderLocalTrustConsentDialog: renderLocalTrustConsentDialog,
      renderLocalDevCard: renderLocalDevCard
    };
  }

  window.WsSettingsExtensionsCards = {
    create: create
  };
})();
