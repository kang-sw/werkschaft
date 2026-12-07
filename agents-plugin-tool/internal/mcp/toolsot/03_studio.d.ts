// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace studio {
    /**
     * List the embedded std clip templates (ref std:<group>/<name>, local key, duration, loop, step count). Read-only.
     * @returnsGo wsdashboard.CompanionStudioStdClip[]
     * @tier 2
     * @brief List the embedded std clip templates (ref std:<group>/<name>, local key, duration, loop, step count).
     */
    function std_list(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Read one embedded std clip template verbatim by ref (std:<group>/<name> from studio.std_list). Read-only.
     * @tier 2
     * @brief Read one embedded std clip template verbatim by ref (std:<group>/<name> from studio.std_list).
     */
    function std_read(args: {
      /**
       * Std clip ref, for example std:motion/nod.
       */
      ref: string;
    }): string;
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Copy one std template into this pack as clips-v2/<key>.clip2.json and register it in the pack catalog; the open Rig Studio tab refreshes. Refuses an existing key unless overwrite is true.
     * @returnsGo wsdashboard.CompanionStudioUnpackResult
     * @tier 2
     * @brief Copy one std template into this pack as clips-v2/<key>.clip2.json and register it in the pack catalog; the open Rig Studio tab refreshes.
     */
    function unpack(args: {
      /**
       * Std clip ref from studio.std_list.
       */
      ref: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Replace an existing clip with the same key. Defaults to false.
       */
      overwrite?: boolean;
      /**
       * Optional local clip key; defaults to the template's own key.
       */
      target_key?: string;
      /**
       * Optional sentinel override key (for example laptop_work or idle); seeds and binds clips_v2.sentinels from its matching std ref instead of actions. With overwrite:true, adopts or replaces an existing orphan clips-v2/<key>.clip2.json.
       */
      sentinel?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Copy an inherited clip (clip_key) or state-machine.js (state_machine: true) from the base pack into this pack so local edits do not affect the base pack; no-op when already local. Refuses specifying both or neither.
     * @returnsGo wsdashboard.CompanionStudioMaterializeResult
     * @tier 2
     * @brief Copy an inherited base-pack clip or state-machine.js into this pack; no-op when already local.
     */
    function materialize(args: {
      /**
       * Inherited clip key from studio.inspect inherited_clips_v2 to materialize locally (mutually exclusive with state_machine).
       */
      clip_key?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * Copy inherited state-machine.js into this pack when true (mutually exclusive with clip_key).
       */
      state_machine?: boolean;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Snapshot this pack and the live Rig Studio state: local clips-v2 keys, inherited_clips_v2 from the base pack, state_machine_source, catalog actions, current selection, playhead and playback, preview validation errors, and VRM bones and expressions. Read-only.
     * @returnsGo wsdashboard.CompanionStudioInspect
     * @tier 2
     * @brief Snapshot this pack and the live Rig Studio state: local clips-v2 keys, inherited_clips_v2, state_machine_source, catalog actions, current selection, playhead and playback, preview validation errors, and VRM bones and expressions.
     */
    function inspect(args: {
      /**
       * "json" for structured output.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Drive the open Rig Studio preview for this pack: select (clip_key or std_ref), play, pause, seek (time_sec), or reload. Waits briefly for the tab to acknowledge; returns connected:false at once when no tab is open.
     * @returnsGo wsdashboard.CompanionStudioPreviewResult
     * @tier 2
     * @brief Drive the open Rig Studio preview for this pack: select (clip_key or std_ref), play, pause, seek (time_sec), or reload.
     */
    function preview(args: {
      /**
       * Preview action.
       */
      action: "select" | "play" | "pause" | "seek" | "reload";
      /**
       * select: a clips-v2 key in this pack.
       */
      clip_key?: string;
      /**
       * "json" for structured output.
       */
      format?: string;
      /**
       * select: a std template ref.
       */
      std_ref?: string;
      /**
       * seek: playhead time in seconds.
       */
      time_sec?: number;
    }): Record<string, unknown>;
  }
}


declare namespace ws {
  namespace studio {
    /**
     * Delete one regular file inside the bound pack. Refuses directories and symlinks. Requires user approval.
     * @tier 2
     * @brief Delete one regular file inside the bound pack.
     */
    function file_delete(args: {
      /** Pack-relative file path. */
      path: string;
    }): string;
    /**
     * Rename one regular file inside the bound pack. Both parent directories must already exist. Refuses directories and symlinks. Requires user approval.
     * @tier 2
     * @brief Rename one regular file inside the bound pack; destination parent must exist.
     */
    function file_rename(args: {
      /** Pack-relative source file path. */
      from: string;
      /** Pack-relative destination file path; parent must exist. */
      to: string;
      /** Replace an existing regular file. Defaults to false. */
      overwrite?: boolean;
    }): string;
  }
}


declare namespace ws {
  namespace studio {
    /**
     * Capture the bound pack's live Rig Studio as a single-frame 4-View PNG or an optional multi-frame Contact Sheet PNG. Optional skeletal_trace overlay diagnoses inter-frame motion. Returns the captured image directly with attachment metadata. Read-only inspection; restores the live camera, pose, playhead and playback. Waits up to 15 seconds for single-frame or 30 seconds for multi-frame capture; returns connected:false when no tab is open.
     * @returnsGo wsdashboard.CompanionStudioCaptureResult
     * @tier 2
     * @brief Capture a single-frame or multi-frame Contact Sheet PNG from the open Rig Studio tab.
     */
    function capture(args: {
      /** Defaults to none. skeletal_trace traces each tile interval with dense pose-only sub-steps and side-colored motion ribbons into a sharp end skeleton over a ~22% ghost avatar, for jitter, IK-snap and arc-kink diagnosis. */
      overlay?: "none" | "skeletal_trace";
      /** Integer 4..24, default 12; requires skeletal_trace overlay. */
      trace_steps?: number;
      /** Default key; requires skeletal_trace overlay. */
      trace_bones?: "key" | "full";
      /** Hide props for unobstructed pose inspection. Defaults to false. */
      hide_props?: boolean;
      /** Uniform sample count, 2..12 capped by view; excludes times_sec. */
      frames?: number;
      /** Range start, 0..600 seconds; requires frames. */
      start_sec?: number;
      /** Range end, greater than start_sec and at most 600; requires frames. */
      end_sec?: number;
      /** Explicit timestamps, 2..12 capped by view, each 0..600; preserves order. */
      times_sec?: Array<number>;
      /** Default quad for single capture, front_side for sequences. */
      view?: "quad" | "front_side" | "current" | "front" | "side" | "top";
      /** "json" for structured output. */
      format?: string;
    }): Record<string, unknown>;
  }
}


declare namespace ws {
  namespace studio {
    /**
     * View an image from this Rig Studio session's inbox/attachments. Returns the image directly with attachment metadata. Read-only; paths outside the bound session's attachments are refused.
     * @returnShape { attachment_path: string; mime_type: string; size_bytes: number }
     * @tier 2
     * @brief View an image attachment belonging to this Rig Studio session.
     */
    function view_attachment(args: {
      /** Attachment filename or absolute path inside this session's inbox/attachments. */
      path: string;
    }): Record<string, unknown>;
  }
}
