#pragma ws stage_compat(common)
#include <ws/stage-compat.glsl>
#include "breach-common.glsl"

out vec4 fragColor;
void main(){
  if (bwLine() > 0.0) discard;
  gl_FragDepth = 0.0;
  fragColor = vec4(0.0);
}
