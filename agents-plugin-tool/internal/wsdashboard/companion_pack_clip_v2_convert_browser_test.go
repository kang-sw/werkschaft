//go:build browser

package wsdashboard

import (
	"bytes"
	"os/exec"
	"testing"
)

func TestCompanionClipV2ConvertRuntime(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for the v2 runtime integration")
	}
	source := []byte(`{"schema":"ws-companion-clip/v1","key":"sample","duration_s":1,"easing":"linear","keyframes":[
 {"t":0,"label":"start","head":{"yaw_deg":0},"expression":{"happy":0}},
 {"t":1,"label":"finish","head":{"yaw_deg":40},"expression":{"happy":1}}]}`)
	out, _, err := convertCompanionClipV1(source, "sample")
	if err != nil {
		t.Fatal(err)
	}
	// Load and sample the actual engine, rather than mirroring cue semantics in Go.
	script := `
 import assert from "node:assert/strict";
 import { readFileSync } from "node:fs";
 import { resolve } from "node:path";
 import { pathToFileURL } from "node:url";
 const base=resolve("../../frontend/src/lib/companion-clip-v2");
 const load=async name=>import(pathToFileURL(resolve(base,name)).href);
 const {loadClipClosure}=await load("closure.ts");
 const {compileClosure}=await load("compile.ts");
 const {createPlayback}=await load("playback.ts");
 const {sampleTrack}=await load("track.ts");
 const {eulerXYZ}=await load("math.ts");
 const raw=readFileSync(0,"utf8");
 const program=compileClosure(await loadClipClosure("sample",source=>source==="v2"?raw:undefined));
 const playback=createPlayback(program);
 for(const [time,yaw,happy] of [[0,0,0],[0.5005,12.8,0.5],[1,25.6,1]]){
  const frame=playback.eval(time,{anchor:()=>undefined},{scrub:true});
  const channels=frame.sources[0].tracks.map(track=>sampleTrack(track,{}));
  const head=channels.find(channel=>channel?.kind==="bone"&&channel.name==="head");
  const expr=channels.find(channel=>channel?.kind==="expr"&&channel.name==="happy");
  const want=eulerXYZ([0,yaw,0]);
  head.rotation.forEach((value,index)=>assert.ok(Math.abs(value-want[index])<1e-8));
  assert.ok(Math.abs(expr.amount-happy)<1e-8);
 }
 assert.deepEqual(program.clips.get("sample").marks,[{tick:0,name:"start"},{tick:1000,name:"finish"}]);
 `
	cmd := exec.Command(node, "--input-type=module", "-e", script)
	cmd.Stdin = bytes.NewReader(out)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("v2 runtime: %v\n%s", err, output)
	}
}
