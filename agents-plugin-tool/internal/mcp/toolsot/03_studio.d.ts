// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace studio {
    /**
     * Read-only catalog of embedded std:<group>/<name> clip templates. Compare duration, loop and step count before copying to a local key. Use a ref with studio.std_read or studio.unpack.
     * @returnsGo wsdashboard.CompanionStudioStdClip[]
     * @tier 2
     * @brief List embedded std clip templates and refs.
     */
    function std_list(args: {
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
    }): Record<string, unknown>[];
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Read-only. Fetch the embedded clip template verbatim by std:<group>/<name> ref from studio.std_list.
     * @tier 2
     * @brief Read a std clip template verbatim.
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
     * Copy a std template to clips-v2/<key>.clip2.json and register the template in the pack catalog. The open Rig Studio tab refreshes. Existing keys require overwrite.
     * @returnsGo wsdashboard.CompanionStudioUnpackResult
     * @tier 2
     * @brief Copy and register a std clip in this pack, refreshing Rig Studio.
     */
    function unpack(args: {
      /**
       * Std clip ref from studio.std_list.
       */
      ref: string;
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
      /**
       * Replace an existing clip with the same key. Defaults to false.
       */
      overwrite?: boolean;
      /**
       * Local clip key, defaulting to the template key.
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
     * Choose exactly one of clip_key or state_machine:true so local edits leave the base pack unchanged. Copying an already local file is a no-op.
     * @returnsGo wsdashboard.CompanionStudioMaterializeResult
     * @tier 2
     * @brief Copy an inherited clip or state-machine.js into this pack.
     */
    function materialize(args: {
      /**
       * Inherited key from studio.inspect inherited_clips_v2.
       */
      clip_key?: string;
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
      /**
       * Copy the inherited state-machine.js into this pack.
       */
      state_machine?: boolean;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Read-only snapshot. Compare local clips-v2 keys with inherited_clips_v2 before copying a base pack clip. Check state_machine_source when diagnosing catalog actions. Diagnose preview validation errors or check the current selection, playhead, VRM bones and expressions.
     * @returnsGo wsdashboard.CompanionStudioInspect
     * @tier 2
     * @brief Inspect the bound pack and live Rig Studio playback.
     */
    function inspect(args: {
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
    }): Record<string, unknown>;
  }
}

declare namespace ws {
  namespace studio {
    /**
     * Drive the open Rig Studio preview for this pack. Select by clip_key or std_ref and seek by time_sec. Wait briefly for acknowledgement. With no tab, return connected:false immediately.
     * @returnsGo wsdashboard.CompanionStudioPreviewResult
     * @tier 2
     * @brief Control the live Rig Studio preview. Select, play, pause, seek or reload.
     */
    function preview(args: {
      /**
       * select requires exactly one of clip_key and std_ref. seek requires time_sec. Omit those fields for play, pause and reload.
       */
      action: "select" | "play" | "pause" | "seek" | "reload";
      /**
       * select: a clips-v2 key in this pack.
       */
      clip_key?: string;
      /**
       * Defaults to text directly and JSON in Code Mode. "json" ignores case and outer whitespace. Other nonblank values give text.
       */
      format?: string;
      /**
       * select: a std template ref.
       */
      std_ref?: string;
      /**
       * seek only, within the clip time range in seconds.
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
     * @brief Delete a regular pack file with user approval.
     */
    function file_delete(args: {
      /** Pack-relative file path. */
      path: string;
    }): string;
    /**
     * Rename one regular file inside the bound pack. Source and destination parent directories must already exist. Refuses directories and symlinks. Requires user approval.
     * @tier 2
     * @brief Rename a regular pack file with user approval. Both parents must exist.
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
     * Read-only Rig Studio capture of the bound pack. Return the captured image directly with attachment metadata (single-frame 4-View or multi-frame Contact Sheet PNG). Restore live camera, pose, playhead and playback. Wait up to 15 seconds for one frame or 30 for a sequence. No open tab returns connected:false. Inspect inter-frame motion with the skeletal_trace overlay to diagnose jitter, IK snaps and arc kinks. With layered:true, deterministically replays the bound state machine over times_sec and returns the layered_events timeline (at most 256 entries) alongside the contact sheet.
     * @returnsGo wsdashboard.CompanionStudioCaptureResult
     * @wireDesc Read-only Rig Studio PNG or Contact Sheet. See ws/doc for skeletal_trace and layered replay.
     * @tier 2
     * @brief Capture Rig Studio PNG or Contact Sheet, with skeletal trace or layered replay.
     */
    function capture(args: {
      /**
       * Default none. skeletal_trace samples dense pose-only sub-steps in each tile interval. Side-colored motion ribbons lead to a sharp end skeleton over a ~22% ghost avatar.
       * @wireOmit
       */
      overlay?: "none" | "skeletal_trace";
      /**
       * Integer 4..24, default 12. Requires skeletal_trace.
       * @integer
       * @wireOmit
       */
      trace_steps?: number;
      /**
       * Default key. Requires skeletal_trace.
       * @wireOmit
       */
      trace_bones?: "key" | "full";
      /**
       * Hide props for pose inspection (default false).
       * @wireOmit
       */
      hide_props?: boolean;
      /**
       * Integer count of uniform samples, 2 to the view limit. Excludes times_sec.
       * @integer
       * @wireOmit
       */
      frames?: number;
      /**
       * 0..600 seconds, default 0. Requires frames.
       * @wireOmit
       */
      start_sec?: number;
      /**
       * After start_sec and at most 600 seconds. Requires frames.
       * @wireOmit
       */
      end_sec?: number;
      /**
       * Timestamps in caller-supplied order, each 0..600 seconds, 2 to the view limit. Excludes frames, start_sec and end_sec. Layered replay requires non-decreasing values within 0..30 seconds.
       * @wireOmit
       */
      times_sec?: Array<number>;
      /**
       * Deterministic Mode D layered replay over times_sec (default false). Requires times_sec; excludes frames, start_sec, end_sec and skeletal_trace. Returns layered_events timeline instead of a plain sequence.
       * @wireOmit
       */
      layered?: boolean;
      /**
       * Injected replay events, at most 64. Requires layered. Excludes layered_preset. When both are omitted with layered, the reset state machine runs pure elapsed progression.
       * @wireOmit
       */
      layered_events?: Array<{
        /** Finite seconds within the layered duration (default max(times_sec)). */
        at_sec: number;
        /** Trimmed non-empty string, at most 64 chars. */
        kind: string;
        /** Optional JSON object payload, preserved verbatim. */
        payload?: Record<string, unknown>;
      }>;
      /**
       * "smoke" runs the built-in smoke sequence. Requires layered. Excludes layered_events.
       * @wireOmit
       */
      layered_preset?: "smoke";
      /**
       * Simulation horizon seconds: at least max(times_sec), at most 30. Requires layered.
       * @wireOmit
       */
      layered_duration_sec?: number;
      /**
       * Default quad for one frame, front_side for sequences. Caps for frames and times_sec: quad 4, front_side 6, current/front/side/top 12.
       * @wireOmit
       */
      view?: "quad" | "front_side" | "current" | "front" | "side" | "top";
      /**
       * Ignored by capture, which always emits JSON. Code Mode parses it by default or for "json" (trimmed, case-insensitive). Other nonblank formats return JSON text.
       * @wireOmit
       */
      format?: string;
    }): Record<string, unknown>;
  }
}


declare namespace ws {
  namespace studio {
    /**
     * Read-only. Return the image directly with attachment metadata. Reject paths outside the bound session's inbox/attachments.
     * @returnShape { attachment_path: string; mime_type: string; size_bytes: number }
     * @tier 2
     * @brief View an image in this Rig Studio session's attachments.
     */
    function view_attachment(args: {
      /** Attachment filename or absolute path inside this session's inbox/attachments. */
      path: string;
    }): Record<string, unknown>;
  }
}
