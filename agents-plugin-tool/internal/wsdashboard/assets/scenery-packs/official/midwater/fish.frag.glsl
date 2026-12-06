#include <ws/stage-compat.glsl>
#include "breach-common.glsl"
#include "water-optics.glsl"

in vec3 vN;
in float vBack;
in float vDist;
in vec3 vW;
out vec4 fragColor;
void main(){
  if (bwLine() > -0.004) discard;
  vec3 rd = bwRay(viewQ());
  BwLight L = bwLight();
  vec3 E = bwSurfaceE(L);
  vec3 Lw = bwLightInWater(L);
  float depthM = max(-vW.y, 0.05);
  vec3 n = normalize(vN);
  // Countershading: dark dorsal, silver belly; caustic dapple on the back.
  vec3 alb = mix(vec3(0.60, 0.68, 0.72), vec3(0.030, 0.070, 0.090), ss(-0.45, 0.55, vBack));
  vec3 Ez = E * BW_ALB * exp(-BW_K * depthM);
  float wrap = 0.40 + 0.60 * max(n.y, 0.0);
  float key = max(dot(n, -Lw), 0.0) * ss(0.0, 0.10, L.up) * L.clear;
  float caus = bwCaustic(vW.xz * 2.4, uTime * (0.8 + 0.6 * uBreach.z));
  vec3 col = alb * (Ez * (1.1 * wrap + 0.9 * key * (0.5 + 1.1 * caus * max(n.y, 0.0))) + uAmb * 0.05);
  col += Ez * 0.15 * pow(1.0 - abs(n.z), 3.0);
  float fog = 1.0 - exp(-(vDist - 1.5) * 0.16 - 0.10);
  col = mix(col, bwVolume(rd, max(-uBreach.x, 0.05), E, L), clamp(fog, 0.0, 1.0));
  fragColor = vec4(bwTone(col), 1.0);
}
