// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in or companion-work). Send authenticated local loopback HTTP requests to the dashboard daemon. GET and HEAD run immediately. Other verbs wait up to 120s for the 1-click confirmation banner in the active local dashboard shell tab unless already approved. Credential-bearing and auth routes, /settings, /shutdown, /api/daemon/bridge-reply and /api/daemon/grants* are forbidden.
     * @returnsGo wsdashboard.DaemonCurlResponse
     * @wireDesc Hosted top-level leads only (opted-in or companion-work). Authenticated dashboard loopback. GET/HEAD run immediately. Other verbs require approval (120s). Credential, auth, settings, shutdown, bridge-reply and grant routes blocked. See ws/doc for limits.
     * @tier 2
     * @brief Send an authenticated loopback HTTP request to the local dashboard.
     */
    function curl(args: {
      /**
       * HTTP verb (e.g. GET, HEAD, POST, PUT, PATCH, DELETE). No controls. Trimmed and uppercased, 1..16 A-Z letters.
       */
      method: string;
      /**
       * Daemon-relative path starting with '/' (no scheme, host, userinfo, query string, fragment, or '..' segments).
       */
      path: string;
      /**
       * Max 256 KiB. Forbidden for GET and HEAD.
       */
      body?: string;
      /**
       * Only Accept and Content-Type are allowed.
       */
      headers?: Record<string, string>;
      /**
       * Optional query parameters.
       */
      query?: Record<string, string>;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Local tab ID for the confirmation banner.
       */
      tab_id?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in, companion-body or companion-work). Return connected dashboard shell tabs with the most recently focused visible tab first. Runs immediately without confirmation.
     * @returnShape { tabs: { tab_id: string; visible: boolean; focused: boolean; last_focused_at: number; active_route?: string; active_reply_id?: string; capabilities: { native_capture: boolean; confirm_banner: boolean; }; view?: string; project?: string; }[] | null }
     * @tier 2
     * @brief List local dashboard tabs in focus order.
     */
    function tabs(args: {
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in, companion-body or companion-work). Capture a bounded accessibility snapshot with active route, framed session, modal state and stable data-ws-* attributes. Omit tab_id for the most recently focused visible tab. Ephemeral ref handles are bound to the snapshot generation and expire on navigation or the next snapshot. Caps: 64 KiB and 1500 nodes. Excludes confirmation banners and masks credentials and password/secret inputs.
     * @returnsGo wsdashboard.DaemonDOMSnapshot
     * @tier 2
     * @brief Inspect a local dashboard tab's semantic DOM and get temporary refs.
     */
    function dom(args: {
      /**
       * When true, include only interactive controls and landmarks.
       */
      interactive_only?: boolean;
      /**
       * Positive node limit capped at 1500.
       */
      max_nodes?: int;
      /**
       * Subtree scope to snapshot: all (default: shell + active frame + open settings modal), shell, frame, or settings.
       */
      scope?: "all" | "shell" | "frame" | "settings";
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Local dashboard tab ID. Defaults to the most recently focused visible tab.
       */
      tab_id?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in or companion-work). Run semantic actions in a local dashboard tab without arbitrary JS evaluation. Non-destructive actions navigate, focus_session, open_settings and select_panel run immediately. Mutating actions click_ref and fill_ref validate the active snapshot generation and ref, then wait up to 120s for the top-level shell's 1-click confirmation banner unless already approved.
     * @returnsGo wsdashboard.DaemonUIResponse
     * @wireDesc Hosted top-level leads only (opted-in or companion-work). Local UI. navigate takes path, focus_session takes reply_id, select_panel takes panel. open_settings accepts section and scope. click_ref/fill_ref require a fresh daemon.dom ref and approval (120s). See ws/doc.
     * @tier 2
     * @brief Drive allowlisted dashboard UI actions.
     */
    function ui(args: {
      /**
       * Allowlisted semantic UI action.
       * @wireOmit
       */
      action: "navigate" | "focus_session" | "open_settings" | "select_panel" | "click_ref" | "fill_ref";
      /**
       * For focus_session: optional conversation entry ID to reveal (#entry=<entry_id>).
       * @wireOmit
       */
      entry_id?: string;
      /**
       * Optional snapshot generation to assert against the tab's active snapshot.
       * @wireOmit
       */
      generation?: int;
      /**
       * For select_panel: semantic dashboard panel to focus or open.
       * @wireOmit
       */
      panel?: "convo" | "conversation" | "board" | "files" | "term" | "terminal" | "git" | "overview" | "ticketmap" | "rail" | "search";
      /**
       * For navigate: daemon-relative path starting with '/' (e.g. '/', '/s/<reply_id>', '/s/<reply_id>#entry=<key>', '/settings').
       * @wireOmit
       */
      path?: string;
      /**
       * For click_ref / fill_ref: ephemeral ref handle from the active daemon.dom snapshot.
       * @wireOmit
       */
      ref?: string;
      /**
       * For focus_session: session reply ID to focus.
       * @wireOmit
       */
      reply_id?: string;
      /**
       * For open_settings: optional config scope.
       * @wireOmit
       */
      scope?: "global" | "project" | "repo" | "session";
      /**
       * For open_settings: optional settings section.
       * @wireOmit
       */
      section?: "workflow" | "appearance" | "scenery" | "prompts" | "agents" | "tiers" | "tier_routing" | "execution" | "review" | "hosted" | "extensions" | "profiles" | "account" | "http_auth" | "voice" | "companion" | "companion_avatars" | "companion_soul" | "compaction" | "adapters" | "about";
      /**
       * For open_settings: optional session reply ID context.
       * @wireOmit
       */
      session?: string;
      /**
       * Your ws session key.
       * @wireOmit
       */
      session_key?: string;
      /**
       * Local dashboard tab ID. Defaults to the most recently focused visible tab.
       * @wireOmit
       */
      tab_id?: string;
      /**
       * For open_settings: optional scope target.
       * @wireOmit
       */
      target?: string;
      /**
       * For fill_ref: input text up to 64 KiB. Sensitive inputs are masked in the confirmation summary.
       */
      value?: string;
      /**
       * For open_settings: optional worktree context.
       * @wireOmit
       */
      worktree?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in or companion-work). Capture local visual state immediately without confirmation. Omit tab_id for the most recently focused visible tab. Prefer a live native desktop WebView PNG (mode=native, live=true, per-session daemon cache, max 8 MiB, never inlined). Otherwise try a configured headless Playwright route render (mode=route_render, live=false), then a bounded daemon.dom snapshot (mode=dom_fallback, live=false, reason=screenshot_unavailable).
     * @returnsGo wsdashboard.DaemonScreenshotResponse
     * @tier 2
     * @brief Capture a dashboard tab image or fall back to a DOM snapshot.
     */
    function screenshot(args: {
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Local dashboard tab ID. Defaults to the most recently focused visible tab.
       */
      tab_id?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in or companion-work). One scoped owner confirmation covers multi-step dashboard control workflows for 1-30 minutes. Skip confirmation if active session grants already cover every scope for the duration.
     * @returnsGo wsdashboard.DaemonPermissionResult
     * @tier 2
     * @brief Request timed dashboard auto-approval for exact scopes.
     */
    function request_permission(args: {
      /**
       * Exact canonical scope keys (no wildcards): daemon.curl:<METHOD>:<normalized_path>, daemon.ui:click_ref, daemon.ui:fill_ref, or mcp:<tool_name> (companion-work callers only).
       * @minItems 1
       */
      scopes: Array<string>;
      /**
       * Requested auto-approval duration in minutes (1..30).
       * @minimum 1
       * @maximum 30
       */
      duration_minutes: int;
      /**
       * Concise human-readable explanation of why these permissions are needed.
       */
      reason: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in, companion-body or companion-work). Overlay a spotlight, pulse or ring with an optional guide comment on a local dashboard element by daemon.dom ref, CSS selector or visible text. No confirmation or product state change. The client advances a static multi-step script via the Next button without model waits (0ms). For hybrid-guide feedback, combine click bubbles (after_click_message, off_target_message) with next_prep_message or a final-step finish_label. Subscribe via ws/daemon.monitor to guide_step and guide_finished events for handoff on a click step, script completion or dismissal.
     * @returnsGo wsdashboard.DaemonHighlightResponse
     * @wireDesc Hosted top-level leads only. Show a highlight via target or steps, or clear. See ws/doc.
     * @tier 2
     * @brief Show or clear a non-mutating dashboard guide highlight.
     */
    function highlight(args: {
      /**
       * show draws or replaces a slot using target or steps. clear removes one slot by id. clear_all removes all slots and forbids id. Only show takes guide fields.
       * @wireOmit
       */
      action: "show" | "clear" | "clear_all";
      /**
       * Immediate bubble on a target click (plain text, max 280 characters).
       * @wireOmit
       */
      after_click_message?: string;
      /**
       * Guide text beside a single highlight (plain text, max 280 characters).
       * @wireOmit
       */
      comment?: string;
      /**
       * Finish button label (max 40 characters). Marks the last step final.
       * @wireOmit
       */
      finish_label?: string;
      /**
       * Trimmed, case-insensitive "text" or "json". Direct default one text line, Code Mode default JSON.
       * @wireOmit
       */
      format?: string;
      /**
       * Slot id, 1..32 ASCII letters, digits, underscores or hyphens. Default "default".
       * @wireOmit
       */
      id?: string;
      /**
       * next shows a Next button (default for scripts). click waits for a target click and returns control to you (default for one highlight).
       * @wireOmit
       */
      interaction?: "next" | "click";
      /**
       * Show Finish on the last step with a localized default label.
       * @wireOmit
       */
      is_final?: boolean;
      /**
       * Next button label, max 40 characters. Localized default.
       * @wireOmit
       */
      next_label?: string;
      /**
       * Working pulse after a click or Next while you prepare the next step (plain text, max 280 characters).
       * @wireOmit
       */
      next_prep_message?: string;
      /**
       * Cursor bubble for clicks outside the target and guide controls (plain text, max 280 characters).
       * @wireOmit
       */
      off_target_message?: string;
      /**
       * Your ws session key.
       * @wireOmit
       */
      session_key?: string;
      /**
       * Static script of 1..12 steps instead of target and comment. Each step needs target (same rules below) or exactly one shorthand ref, selector or text. Guide message (alias label) is plain text up to 280 characters. Top-level defaults apply to style, interaction, next_label, after_click_message, off_target_message and next_prep_message. The same character limits apply per step. Only the last step takes finish_label or is_final, including top-level defaults.
       * @wireOmit
       */
      steps?: Array<{
        after_click_message?: string;
        finish_label?: string;
        interaction?: "next" | "click";
        is_final?: boolean;
        label?: string;
        message?: string;
        next_label?: string;
        next_prep_message?: string;
        off_target_message?: string;
        ref?: string;
        selector?: string;
        style?: "spotlight" | "pulse" | "ring";
        target?: object;
        text?: string;
      }>;
      /**
       * Overlay style, default spotlight.
       * @wireOmit
       */
      style?: "spotlight" | "pulse" | "ring";
      /**
       * Local dashboard tab ID. Defaults to the most recently focused visible tab.
       * @wireOmit
       */
      tab_id?: string;
      /**
       * Exactly one of ref (ephemeral handle from the active daemon.dom snapshot), selector (CSS, max 256 bytes, no controls) or text (visible text or accessible name, max 200 characters). Optional positive snapshot generation applies only to ref.
       * @wireOmit
       */
      target?: {
        generation?: int;
        ref?: string;
        selector?: string;
        text?: string;
      };
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Hosted top-level leads only (opted-in, companion-body or companion-work). Start, stop or inspect an opt-in, time-limited subscription to local structural UI events. Receive debounced system messages, max 12 deliveries per minute. No typed text. One monitor per session. Starting a new one replaces it.
     * @returnsGo wsdashboard.DaemonMonitorStatus
     * @tier 2
     * @brief Monitor structural dashboard UI events without typed text.
     */
    function monitor(args: {
      /**
       * Only start takes event, timing and card options.
       */
      action: "start" | "stop" | "status";
      /**
       * Batch window, 300..2000 ms (default 400).
       */
      debounce_ms?: int;
      /**
       * Default first six. Opt in to guide_step and guide_finished.
       */
      events?: Array<"tab_switched" | "section_changed" | "modal_opened" | "modal_closed" | "route_changed" | "highlight_clicked" | "guide_step" | "guide_finished">;
      /**
       * Trimmed, case-insensitive "text" or "json". Direct default one text line, Code Mode default JSON.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Start-card subtitle, max 200 characters.
       */
      subtitle?: string;
      /**
       * Start card and badge name, max 120 characters. No secrets.
       */
      title?: string;
      /**
       * 60..900 seconds (default 600).
       */
      ttl_sec?: int;
    }): Record<string, unknown>;
  }
}

