// Reference companion state machine (placeholder: delegates to the built-in
// engine). Replaced by the full port of the built-in rules.
export function onEvent(event, ctx) {
  return ctx.builtin ? ctx.builtin.onEvent(event, ctx) : null;
}

export function tick(dtMs, ctx) {
  return ctx.builtin ? ctx.builtin.tick(dtMs, ctx) : null;
}
