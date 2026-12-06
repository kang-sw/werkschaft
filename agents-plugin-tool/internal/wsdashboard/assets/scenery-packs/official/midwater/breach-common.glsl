#include "camera.glsl"

float waves(vec2 p, float fp, out vec2 grad){
  float h = 0.0, amp = 0.26, fr = 0.42, ang = 0.35;
  grad = vec2(0.0);
  for (int i = 0; i < 6; i++) {
    vec2 d = vec2(sin(ang), cos(ang));
    float ph = dot(d, p) * fr + uTime * sqrt(9.8 * fr) * 0.55 + float(i) * 1.7;
    float w = exp(sin(ph) - 1.0);
    float fade = 1.0 - ss(0.45, 1.3, fr * fp);
    h += amp * w * fade;
    grad += d * (amp * w * cos(ph) * fr * fade);
    amp *= 0.6; fr *= 1.9; ang += 2.39996;
  }
  return h;
}
const float BW_MEAN = 0.2887;  // mean of the 6-octave field: 0.4658 * sum(amp)
const float BW_DISP = 0.55;    // Ocean normal scale, i.e. the displacement it implies
vec2 bwP(vec2 xz){ return xz + vec2(0.0, uTime * 0.25); }
float bwHeight(vec2 xz){ vec2 g; return (waves(bwP(xz), 0.0, g) - BW_MEAN) * BW_DISP; }
// Dome-port lens: the glass spans 2R metres vertically; x is metres along the glass.
float bwLensX(){ return (gl_FragCoord.x / uRes.x - 0.5) * 2.0 * uCam.w * uRes.x / uRes.y; }
// Pane fraction of the waterline at glass x; camY = -R puts the mean line at the
// top edge, camY = +R at the bottom (scrolling up moves the line DOWN).
float bwLineAt(float eta){ return 0.5 + 0.5 * (eta - uBreach.x) / uCam.w; }
float bwLine(){ return gl_FragCoord.y / uRes.y - bwLineAt(bwHeight(vec2(bwLensX(), 0.0))); }
