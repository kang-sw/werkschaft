import * as codec from "./lib/capture-serialization.ts";

// Self-contained classic bundle: composer sends never import the camera UI.
Object.assign(window, { WsCaptureSerialization: codec });
