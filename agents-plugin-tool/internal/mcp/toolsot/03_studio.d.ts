// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace studio {
    /**
     * List the embedded std clip templates (ref std:<group>/<name>, local key, duration, loop, step count). Read-only.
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
     * Snapshot this pack and the live Rig Studio state: local clips-v2 keys, catalog actions, current selection, playhead and playback, preview validation errors, and VRM bones and expressions. Read-only.
     * @tier 2
     * @brief Snapshot this pack and the live Rig Studio state: local clips-v2 keys, catalog actions, current selection, playhead and playback, preview validation errors, and VRM bones and expressions.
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
     * Capture the bound pack's live Rig Studio as a four-view PNG attachment. Read-only inspection; preserves the live camera, pose, and playhead. Waits up to 15 seconds; returns connected:false when no tab is open.
     * @tier 2
     * @brief Capture a four-view PNG attachment from the open Rig Studio tab.
     */
    function capture(args: {
      /** Hide props for unobstructed pose inspection. Defaults to false. */
      hide_props?: boolean;
      /** "json" for structured output. */
      format?: string;
    }): Record<string, unknown>;
  }
}
