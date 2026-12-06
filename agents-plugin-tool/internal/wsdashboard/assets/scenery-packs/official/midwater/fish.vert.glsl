#pragma ws stage_compat(common)
#include <ws/stage-compat.glsl>
#include "camera.glsl"

layout(location = 0) in vec3 aPos;   // x: nose (+1) .. tail (-1.42), y: dorsal, z: lateral
layout(location = 1) in vec4 aFish;  // x: school + seed, y: world height (m), z: distance, w: swim rate (signed)
out vec3 vN;
out float vBack;
out float vDist;
out vec3 vW;
// World -> breach camera (inverse pitch, dome widening) -> production window projection.
vec4 bwProject(vec3 pos, vec3 ro){
  vec3 v = pos - ro;
  float c = cos(uCam.x), s = sin(uCam.x);
  vec3 vc = vec3(v.x / uCam.y, (v.y * c - v.z * s) / uCam.y, v.y * s + v.z * c);
  return projectWin(ro + vc, ro, uCam.z, 0.1, 40.0);
}
void main(){
  float school = floor(aFish.x), seed = fract(aFish.x);
  float t = uTime, rate = aFish.w;
  float phase = seed * 0.9 + t * rate + school * 2.1;
  float R = 3.3 + 1.3 * fract(school * 0.37);
  float zA = 1.1 + 0.7 * fract(school * 0.71);
  float bob = 0.12 * sin(phase * 1.7 + seed * 6.2831);
  vec3 center = vec3(sin(phase) * R, aFish.y + bob, aFish.z + cos(phase) * zA);
  vec3 jitter = vec3(hash21(vec2(seed, 1.3)), hash21(vec2(seed, 2.9)), hash21(vec2(seed, 4.7))) - 0.5;
  center += jitter * vec3(1.0, 0.30, 1.1) + 0.07 * vec3(sin(t * 0.9 + seed * 20.0), sin(t * 1.3 + seed * 11.0), cos(t * 0.7 + seed * 5.0));
  center.y = min(center.y, -0.32);
  vec3 tangent = normalize(vec3(cos(phase) * R, 0.20 * cos(phase * 1.7 + seed * 6.2831), -sin(phase) * zA) * sign(rate));
  vec3 side = normalize(cross(vec3(0.0, 1.0, 0.0), tangent));
  vec3 up = cross(tangent, side);
  float size = (0.15 + 0.13 * fract(school * 0.53)) * (0.82 + 0.36 * fract(seed * 7.3));
  float body = clamp((1.0 - aPos.x) * 0.5, 0.0, 1.25);
  float swim = t * (8.0 + 3.0 * seed) + seed * 6.2831 + aPos.x * 2.6;
  vec3 local = vec3(aPos.x, aPos.y, aPos.z + sin(swim) * 0.26 * body * body);
  vec3 pos = center + size * (tangent * local.x + up * local.y + side * local.z);
  vec3 nl = normalize(vec3(0.12 * aPos.x, aPos.y * 3.0, aPos.z * 7.0) + vec3(0.0, 1e-3, 0.0));
  vN = normalize(tangent * nl.x + up * nl.y + side * nl.z);
  vBack = aPos.y * 4.5;
  vW = pos;
  vec3 ro = vec3(0.0, uBreach.x, 0.0);
  vDist = length(pos - ro);
  gl_Position = bwProject(pos, ro);
}
