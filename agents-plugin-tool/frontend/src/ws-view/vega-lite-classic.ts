// Lazy classic bundle for <v:chart>. A view frame loads it (before the ws-view
// bundle) only when its source contains a chart, so non-chart frames never
// parse Vega or the chart runtime. Import does no browser work beyond
// publishing the bridge; chart.ts owns compilation, sandboxing and rendering
// and is reachable from ws-view only through bridge.mountChart.
import { compile } from "vega-lite";
import { expressionFunction, parse, View, Warn } from "vega";
import { expressionInterpreter } from "vega-interpreter";
import { createChartController } from "./chart.ts";
import type { VegaLiteBridge } from "./types.ts";
import { installExpressionBarrier } from "./vega-expr-barrier.ts";

// Bound generator/regex expression functions before any chart view parses.
installExpressionBarrier(expressionFunction);

const bridge: VegaLiteBridge = {
  compile, parse, View, expressionInterpreter, warnLogLevel: Warn,
  mountChart(block, deps) { return createChartController(block, { doc: deps.doc, global: deps.global, bridge }); }
};
(window as unknown as { __wbVegaLite?: VegaLiteBridge }).__wbVegaLite = bridge;
