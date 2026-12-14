// Lazy classic bundle for <v:chart>. A view frame loads it (before the ws-view
// bundle) only when its source contains a chart, so non-chart frames never
// parse Vega. Import does no browser work beyond publishing the bridge; chart.ts
// owns compilation, sandboxing and rendering.
import { compile } from "vega-lite";
import { parse, View, Warn } from "vega";
import { expressionInterpreter } from "vega-interpreter";
import type { VegaLiteBridge } from "./types.ts";

const bridge: VegaLiteBridge = { compile, parse, View, expressionInterpreter, warnLogLevel: Warn };
(window as unknown as { __wbVegaLite?: VegaLiteBridge }).__wbVegaLite = bridge;
