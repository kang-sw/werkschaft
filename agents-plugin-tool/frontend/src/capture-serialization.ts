import * as codec from "./lib/capture-serialization.ts";
import { captureLineageState, projectCaptureContext } from "./lib/capture-projection.ts";

// Self-contained classic bundle: composer sends never import the camera UI.
// The projection pair matches the lazily rebound preview-region-capture
// module, so a restored capture regenerates its DOM lineage under either binding.
Object.assign(window, { WsCaptureSerialization: { ...codec, projectCaptureContext, captureLineageState } });
