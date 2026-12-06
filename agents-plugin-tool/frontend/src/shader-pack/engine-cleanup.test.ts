import assert from "node:assert/strict";
import test from "node:test";
import { createShaderPackEngine } from "./engine.ts";
import { hostFrame, pack } from "./testing/engine-fixtures.ts";
import { recordingGL } from "./testing/recording-gl.ts";

for (const action of ["unload", "dispose", "reload"] as const) {
  test(`engine ${action} releases a bound retired program before the shared sky can snapshot it`, async () => {
    const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
    await engine.setShaderPack(pack()); engine.render(hostFrame());
    const current = r.currentProgram; assert.ok(current);
    r.reset();
    if (action === "unload") await engine.setShaderPack(null);
    else if (action === "dispose") engine.dispose();
    else { const next = pack({}, { "out.glsl": "out vec4 color; void main(){color=vec4(.5);}" }); next.rev = "new"; await engine.setShaderPack(next); }
    assert.ok(r.calls.some(c => c.name === "deleteProgram" && c.args[0] === current));
    assert.notEqual(r.currentProgram, current, "delete-pending programs must not escape to saveGL/restoreGL");
    engine.dispose();
  });
}

test("retiring pack programs leaves a caller-owned bound program alone", async () => {
  const r = recordingGL(), engine = createShaderPackEngine(r.gl, { slot: "gallery" });
  await engine.setShaderPack(pack());
  const external = r.gl.createProgram(); r.gl.useProgram(external);
  await engine.setShaderPack(null); assert.equal(r.currentProgram, external);
  engine.dispose();
});
