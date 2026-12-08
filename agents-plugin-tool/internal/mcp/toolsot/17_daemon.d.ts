// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace daemon {
    /**
     * Issue an authenticated local loopback HTTP request to the dashboard daemon itself (opted-in top-level hosted leads only). GET and HEAD execute immediately; all other HTTP verbs block up to 120s behind a 1-click user confirmation banner in the active local dashboard shell tab. Credential-bearing routes, auth routes, /settings, /shutdown, /api/daemon/bridge-reply, and /api/daemon/grants* are always forbidden.
     * @returnsGo wsdashboard.DaemonCurlResponse
     * @tier 2
     * @brief Send an authenticated loopback request to this dashboard; opted-in hosted leads only.
     */
    function curl(args: {
      /**
       * HTTP method (e.g. GET, HEAD, POST, PUT, PATCH, DELETE). GET and HEAD run immediately; all other methods require 1-click confirmation.
       */
      method: string;
      /**
       * Daemon-relative path starting with '/' (no scheme, host, userinfo, query string, fragment, or '..' segments).
       */
      path: string;
      /**
       * Optional request body (POST-class methods only; max 256 KiB; rejected for GET and HEAD).
       */
      body?: string;
      /**
       * Optional request headers. Only Accept and Content-Type are allowed; all other headers are rejected.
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
       * Optional explicit local dashboard tab ID for routing a confirmation banner.
       */
      tab_id?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * List connected local dashboard shell tabs ordered from most recently focused visible tab first (opted-in top-level hosted leads only). Runs immediately without confirmation.
     * @returnShape { tabs: { tab_id: string; visible: boolean; focused: boolean; last_focused_at: number; active_route?: string; active_reply_id?: string; capabilities: { native_capture: boolean; confirm_banner: boolean; }; view?: string; project?: string; }[] | null }
     * @tier 2
     * @brief List connected dashboard tabs, most recently focused first; opted-in hosted leads only.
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
     * Capture a bounded semantic/accessibility DOM snapshot of the targeted local dashboard tab (most recently focused visible tab by default, or explicit tab_id). Includes active route, framed session, modal state, stable data-ws-* attributes, and ephemeral ref handles bound to snapshot generation (invalidated by the next snapshot or navigation). Hard caps: 64 KiB and 1500 nodes. Excludes confirmation banners and masks password/secret inputs and credentials.
     * @returnsGo wsdashboard.DaemonDOMSnapshot
     * @tier 2
     * @brief Read a bounded semantic snapshot of a dashboard tab; defaults to the most recently focused visible tab.
     */
    function dom(args: {
      /**
       * When true, include only interactive controls and landmarks.
       */
      interactive_only?: boolean;
      /**
       * Optional node limit clamped to [1, 1500].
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
       * Optional explicit local dashboard tab ID (defaults to most recently focused visible tab).
       */
      tab_id?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Drive strictly allowlisted semantic UI actions in the targeted local dashboard tab (zero arbitrary JS eval). Non-destructive actions (navigate, focus_session, open_settings, select_panel) run immediately; mutating actions (click_ref, fill_ref) validate snapshot generation/ref and block up to 120s behind the top-level shell 1-click user confirmation banner.
     * @returnsGo wsdashboard.DaemonUIResponse
     * @tier 2
     * @brief Drive allowlisted UI actions in a local tab.
     */
    function ui(args: {
      /**
       * Allowlisted semantic UI action.
       */
      action: "navigate" | "focus_session" | "open_settings" | "select_panel" | "click_ref" | "fill_ref";
      /**
       * For focus_session: optional conversation entry ID to reveal (#entry=<entry_id>).
       */
      entry_id?: string;
      /**
       * Optional snapshot generation to assert against the tab's active snapshot.
       */
      generation?: int;
      /**
       * For select_panel: semantic dashboard panel to focus or open.
       */
      panel?: "convo" | "conversation" | "board" | "files" | "term" | "terminal" | "git" | "overview" | "ticketmap" | "rail" | "search";
      /**
       * For navigate: daemon-relative path starting with '/' (e.g. '/', '/s/<reply_id>', '/s/<reply_id>#entry=<key>', '/settings').
       */
      path?: string;
      /**
       * For click_ref / fill_ref: ephemeral ref handle from the active daemon.dom snapshot.
       */
      ref?: string;
      /**
       * For focus_session: session reply ID to focus.
       */
      reply_id?: string;
      /**
       * For open_settings: optional config scope.
       */
      scope?: "global" | "project" | "repo" | "session";
      /**
       * For open_settings: optional settings section.
       */
      section?: "workflow" | "appearance" | "scenery" | "prompts" | "agents" | "tiers" | "tier_routing" | "execution" | "review" | "hosted" | "extensions" | "profiles" | "account" | "voice" | "companion" | "companion_avatars" | "companion_soul" | "compaction" | "adapters";
      /**
       * For open_settings: optional session reply ID context.
       */
      session?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional explicit local dashboard tab ID (defaults to most recently focused visible tab).
       */
      tab_id?: string;
      /**
       * For open_settings: optional scope target.
       */
      target?: string;
      /**
       * For fill_ref: text value to fill into the referenced input (max 64 KiB; masked in confirmation summary for sensitive inputs).
       */
      value?: string;
      /**
       * For open_settings: optional worktree context.
       */
      worktree?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Capture visual state of the targeted local dashboard tab (most recently focused visible tab by default, or explicit tab_id). Runs immediately without confirmation. Staged selection: Tier A native desktop WebView PNG (mode='native', live=true) written under the daemon's per-session cache directory (max 8 MiB, never inlined); else Tier B optional headless Playwright route render (mode='route_render', live=false) when configured at runtime; else Tier C honest dom_fallback (mode='dom_fallback', live=false, reason='screenshot_unavailable') with a bounded daemon.dom snapshot.
     * @returnsGo wsdashboard.DaemonScreenshotResponse
     * @tier 2
     * @brief Capture a dashboard tab's visual state; defaults to the most recently focused visible tab.
     */
    function screenshot(args: {
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * Optional explicit local dashboard tab ID (defaults to most recently focused visible tab).
       */
      tab_id?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Request scoped timed auto-approval (1-30m) for multi-step dashboard control workflows in one confirmation (opted-in top-level leads and companion-work only). Fast-passes when active session grants already cover all scopes for the requested duration.
     * @returnsGo wsdashboard.DaemonPermissionResult
     * @tier 2
     * @brief Request timed scoped dashboard auto-approval in one owner confirmation; leads or companion-work only.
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
     * Draw a non-mutating guide highlight (spotlight, pulse, or ring with an optional short comment) over one element in the targeted local dashboard tab, or clear highlights. Runs immediately without confirmation; changes no product state. Target by daemon.dom ref, CSS selector, or visible text. Optional hybrid-guide fields run as 0ms client reflexes with no model wait: after_click_message (bubble after the user clicks the target), off_target_message (micro-bubble at the cursor when they click elsewhere), next_prep_message (shown while you prepare the next step), finish_label (final-step Finish button), and steps[] (a static multi-step script the client advances with a Next button; control returns to you only for a click step, a finished script, or a dismissal, via ws/daemon.monitor events guide_step and guide_finished). Default output is one compact line; pass format=json for the structured object.
     * @returnsGo wsdashboard.DaemonHighlightResponse
     * @tier 2
     * @brief Show or clear an element highlight with an optional guide comment; does not change the target.
     */
    function highlight(args: {
      /**
       * show draws or replaces a highlight slot; clear removes one slot; clear_all removes every highlight.
       */
      action: "show" | "clear" | "clear_all";
      /**
       * For show: bubble shown at 0ms when the user clicks the highlighted target (at most 280 characters, plain text).
       */
      after_click_message?: string;
      /**
       * For show: optional guide text shown beside the highlight (at most 280 characters; rendered as plain text).
       */
      comment?: string;
      /**
       * For show: label of the prominent Finish button; marks the (last) step as final (at most 40 characters).
       */
      finish_label?: string;
      /**
       * "json" for the structured result; default is one compact text line.
       */
      format?: string;
      /**
       * Highlight slot id (letters, digits, '_' or '-', at most 32), default "default". Not accepted with clear_all.
       */
      id?: string;
      /**
       * For show: next shows a Next button (default for steps[]); click waits for the user to click the target, then hands control back to you (default for a single highlight).
       */
      interaction?: "next" | "click";
      /**
       * For show: mark this (last) step final, so it shows the Finish button with a localized default label.
       */
      is_final?: boolean;
      /**
       * For show: Next button label (at most 40 characters; localized default).
       */
      next_label?: string;
      /**
       * For show: message with a working pulse while you prepare the next step after a click or Next (at most 280 characters, plain text).
       */
      next_prep_message?: string;
      /**
       * For show: micro-bubble shown at the cursor when the user clicks outside the target and guide controls (at most 280 characters, plain text).
       */
      off_target_message?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * For show: static step script (at most 12) in place of target and comment. Top-level interaction, next_label, after_click_message, off_target_message, next_prep_message, and style are defaults for steps that omit them; finish_label and is_final close the last step. Each step: one of target or ref/selector/text, message (alias label), style, interaction, next_label, after_click_message, off_target_message, next_prep_message, and (last step only) finish_label or is_final.
       */
      steps?: Array<{
        /**
         * Bubble after the target click.
         */
        after_click_message?: string;
        /**
         * Finish button label (last step only).
         */
        finish_label?: string;
        /**
         * next (Next button, 0ms) or click (user clicks the target; control returns to you).
         */
        interaction?: "next" | "click";
        /**
         * Mark the last step final.
         */
        is_final?: boolean;
        /**
         * Alias of message.
         */
        label?: string;
        /**
         * Guide text for this step (at most 280 characters).
         */
        message?: string;
        /**
         * Next button label.
         */
        next_label?: string;
        /**
         * Working message while you prepare the next step.
         */
        next_prep_message?: string;
        /**
         * Cursor bubble for a click elsewhere.
         */
        off_target_message?: string;
        /**
         * Shorthand for target.ref.
         */
        ref?: string;
        /**
         * Shorthand for target.selector.
         */
        selector?: string;
        /**
         * Overlay style for this step.
         */
        style?: "spotlight" | "pulse" | "ring";
        /**
         * Exactly one of ref, selector, or text (as the top-level target).
         */
        target?: object;
        /**
         * Shorthand for target.text.
         */
        text?: string;
      }>;
      /**
       * For show: overlay style, default spotlight.
       */
      style?: "spotlight" | "pulse" | "ring";
      /**
       * Optional explicit local dashboard tab ID (defaults to most recently focused visible tab).
       */
      tab_id?: string;
      /**
       * For show: exactly one of ref, selector, or text.
       */
      target?: {
        /**
         * Optional snapshot generation to assert (ref targets only).
         */
        generation?: int;
        /**
         * Ephemeral ref handle from the active daemon.dom snapshot.
         */
        ref?: string;
        /**
         * CSS selector (at most 256 bytes).
         */
        selector?: string;
        /**
         * Visible text or accessible name (at most 200 characters).
         */
        text?: string;
      };
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace daemon {
    /**
     * Start, stop, or inspect an opt-in, time-limited subscription to structural local dashboard UI events (debounced, max 12 deliveries per minute, delivered as system messages). Never carries typed text. One monitor per session; start replaces it. format=json for structured output.
     * @returnsGo wsdashboard.DaemonMonitorStatus
     * @tier 2
     * @brief Monitor structural dashboard UI events for a bounded time; excludes typed text, max 12 deliveries/min.
     */
    function monitor(args: {
      /**
       * start (or replace), stop, or status.
       */
      action: "start" | "stop" | "status";
      /**
       * For start: batch ms, default 400 (300-2000).
       */
      debounce_ms?: int;
      /**
       * For start: events to receive (default the first six; guide_* are opt-in).
       */
      events?: Array<"tab_switched" | "section_changed" | "modal_opened" | "modal_closed" | "route_changed" | "highlight_clicked" | "guide_step" | "guide_finished">;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Your ws session key.
       */
      session_key?: string;
      /**
       * For start: optional start-card subtitle (max 200 chars).
       */
      subtitle?: string;
      /**
       * For start: short name (max 120 chars) shown on a start card, then as the badge. No secrets.
       */
      title?: string;
      /**
       * For start: seconds, default 600 (60-900).
       */
      ttl_sec?: int;
    }): Record<string, unknown>;
  }
}

