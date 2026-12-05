import type { MixedPose } from "./companion-clip-v2/mixer.ts";

const leftArm = /^left(?:Shoulder|UpperArm|LowerArm|Hand|Thumb|Index|Middle|Ring|Little)/;
const rightArm = /^right(?:Shoulder|UpperArm|LowerArm|Hand|Thumb|Index|Middle|Ring|Little)/;

// One guard per avatar; callbacks and ownership storage survive every frame.
export function createPoseOwnership(write: (name: string, x: number, y: number, z: number) => void) {
  let pose: MixedPose | undefined;
  const guard = {
    left: false, right: false,
    update(next?: MixedPose) {
      pose = next;
      guard.left = guard.right = !!next?.full;
      next?.touched.forEach(scan);
    },
    allowArm(name: string) { return name === "hand_l" ? !guard.left : !guard.right; },
    setBoneEuler(name: string, x: number, y: number, z: number) {
      if (!pose?.full && !pose?.touched.has(name)) write(name, x, y, z);
    }
  };
  function scan(name: string) {
    if (leftArm.test(name)) guard.left = true;
    if (rightArm.test(name)) guard.right = true;
  }
  return guard;
}
