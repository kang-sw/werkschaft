# View recipes

Copy and adapt a recipe with real data only; never ship the sample numbers. Wrap each in `<wb:raw>` with `<ws:view>` at column 0 inside `<wb:panel>`, per the view grammar.

## Bar comparison

Use when comparing a few categories on one measure (before/after, per-item totals).

```xml recipe
<ws:view>
<v:grid cols="2"><v:metric label="p95 latency" value="180" unit="ms" delta="-22%" tone="green"/><v:metric label="Error rate" value="0.4" unit="%" delta="-0.1" tone="green"/></v:grid>
<v:chart title="p95 latency by endpoint (ms)" height="auto">{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"endpoint":"search","phase":"before","ms":240},{"endpoint":"search","phase":"after","ms":180},{"endpoint":"login","phase":"before","ms":120},{"endpoint":"login","phase":"after","ms":95},{"endpoint":"export","phase":"before","ms":410},{"endpoint":"export","phase":"after","ms":330}]},"mark":"bar","encoding":{"y":{"field":"endpoint","type":"nominal"},"x":{"field":"ms","type":"quantitative","title":"ms"},"yOffset":{"field":"phase"},"color":{"field":"phase","type":"nominal"}}}</v:chart>
</ws:view>
```

## Multi-series trend

Use when showing how two or more series move over an ordered axis such as weeks.

```xml recipe
<ws:view>
<v:chart title="Build minutes per week" height="auto">{"$schema":"https://vega.github.io/schema/vega-lite/v5.json","data":{"values":[{"week":"W1","minutes":14,"suite":"unit"},{"week":"W2","minutes":13,"suite":"unit"},{"week":"W3","minutes":11,"suite":"unit"},{"week":"W1","minutes":32,"suite":"integration"},{"week":"W2","minutes":35,"suite":"integration"},{"week":"W3","minutes":28,"suite":"integration"}]},"mark":{"type":"line","point":true},"encoding":{"x":{"field":"week","type":"ordinal","title":"week"},"y":{"field":"minutes","type":"quantitative","title":"minutes"},"color":{"field":"suite","type":"nominal"}}}</v:chart>
</ws:view>
```

## KPI, comparison and folded evidence

Use for a verdict at a glance: headline numbers, an option comparison, provenance folded away.

```xml recipe
<ws:view>
<v:grid cols="3"><v:metric label="Throughput" value="1200" unit="req/s" delta="+15%" tone="green"/><v:metric label="Memory" value="512" unit="MB" delta="+8%" tone="amber"/><v:metric label="Cost" value="40" unit="USD/day" delta="-5%" tone="green"/></v:grid>
<v:compare><v:card title="Option A" badge="current" tone="muted">Simple to operate; higher memory use.</v:card><v:card title="Option B" badge="proposed" tone="blue">Faster under load; needs one more component.</v:card></v:compare>
<v:deep summary="Evidence and provenance" badge="3 sources"><v:kv k="Load test" v="2 runs, 10 min each"/><v:kv k="Cost estimate" v="billing export, last 7 days"/><v:kv k="Memory" v="process metrics, peak"/></v:deep>
</ws:view>
```
