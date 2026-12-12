// Distances in km, coefficients in inverse km. The short axes resolve
// the dense lower atmosphere and grazing paths with quadratic coordinates.
const medium = `#version 300 es
precision highp float;
precision highp sampler2D;
uniform vec3 uAir; // aerosol loading, overcast, night adaptation
out vec4 outColor;
const float earth = 6360.0;
const float roof = 100.0;
const vec3 rayleigh = vec3(0.005802, 0.013558, 0.0331);
const vec3 ozone = vec3(0.00065, 0.001881, 0.000085);

vec3 airAt(float h, out vec3 r, out float m) {
  r = rayleigh * exp(-h / 8.0);
  m = 0.003996 * uAir.x * exp(-h / 1.2);
  return r + m * 1.11 + ozone * max(0.0, 1.0 - abs(h - 25.0) / 15.0);
}
float pathEnd(float h, float y) {
  float b = (earth + h) * y;
  float ground = b*b - h * (2.0*earth + h);
  if (y < 0.0 && ground >= 0.0) return -b - sqrt(ground);
  return sqrt(b*b + (roof-h)*(2.0*earth + h + roof)) - b;
}
float altitude(float h, float y, float t) {
  float r = earth + h;
  return max(0.0, sqrt(r*r + t*(2.0*r*y + t)) - earth);
}
vec2 airCoord(float h, float y) {
  return vec2(sqrt(clamp((y+0.2)/1.2,0.0,1.0)), sqrt(h/roof));
}
float solarCos(float x) { return 1.2*x*x - 0.2; }
`;

export const TRANSMITTANCE_FRAGMENT = medium + `
void main() {
  vec2 uv = gl_FragCoord.xy / vec2(128,48);
  float h = roof * uv.y*uv.y, y = solarCos(uv.x);
  float end = pathEnd(h,y);
  vec3 tau = vec3(0.0);
  for (int i=0; i<40; ++i) {
    vec3 r; float m;
    tau += airAt(altitude(h,y,end*(float(i)+0.5)/40.0), r, m);
  }
  float lit = step(roof-0.1, altitude(h,y,end));
  outColor = vec4(lit * exp(-tau * (end/40.0)), 1.0);
}`;

// Angular quadrature of isotropic radiance and the fraction scattered
// again. Summing the geometric series gives the higher orders.
export const MULTIPLE_FRAGMENT = medium + `
uniform sampler2D uTrans;
void main() {
  vec2 uv = gl_FragCoord.xy / vec2(32,16);
  float h = roof*uv.y*uv.y, sunY = solarCos(uv.x);
  vec3 source = vec3(0.0), feedback = vec3(0.0);
  for (int j=0; j<12; ++j) {
    float y = (float(j)+0.5)/6.0 - 1.0;
    float mu = sunY*y + sqrt((1.0-y*y)*(1.0-sunY*sunY))*cos(float(j)*2.399963);
    float ds = pathEnd(h,y)/16.0;
    vec3 T = vec3(1.0);
    for (int i=0; i<16; ++i) {
      float t = ds*(float(i)+0.5);
      float a = altitude(h,y,t);
      vec3 r; float m;
      vec3 k = airAt(a,r,m), tr = exp(-k*ds);
      vec3 scatter = T * (r+m) * (1.0-tr) / max(k, vec3(1e-8));
      float localSun = ((earth+h)*sunY + mu*t)/(earth+a);
      source += scatter * textureLod(uTrans,airCoord(a,localSun),0.0).rgb;
      feedback += scatter;
      T *= tr;
    }
    if (altitude(h,y,16.0*ds) < 0.1)
      source += T * 0.22 * max(sunY,0.0) * textureLod(uTrans,airCoord(0.0,sunY),0.0).rgb;
  }
  outColor = vec4(source / max(vec3(0.1),12.0-feedback),1.0);
}`;

// One atlas fits the reserved bank slot. The bottom 96 rows store
// sky-view radiance, the next 31 store aerial transmittance by distance
// and elevation, and the last row stores sunlight by altitude.
export const VIEW_FRAGMENT = medium + `
uniform sampler2D uTrans;
uniform sampler2D uMulti;
uniform float uSunY;
uniform float uEncoded;
void main() {
  vec2 p = gl_FragCoord.xy - 0.5;
  float x = p.x/191.0;
  float night = smoothstep(0.08,1.0,uAir.z);
  float twilight = 1.0 - smoothstep(0.12,0.48,uSunY);
  // The presets keep a positive key elevation for terrain, even at night.
  // Continue the atmospheric solar path through civil twilight.
  float ySun = uSunY - twilight * (0.121 + 0.035*smoothstep(0.14,0.21,uSunY)) - night * (uSunY + 0.16);
  if (p.y > 126.5) {
    vec3 direct = textureLod(uTrans,airCoord(x*12.0,ySun),0.0).rgb;
    outColor = vec4(mix(direct,vec3(0.023,0.036,0.068),night),1.0);
    return;
  }
  bool aerial = p.y >= 96.0;
  float v = aerial ? (p.y-96.0)/30.0 : p.y/95.0;
  float y = v*v;
  float mu = y*ySun + sqrt(max(0.0,(1.0-y*y)*(1.0-ySun*ySun))) * (2.0*x-1.0);
  float pr = 0.75*(1.0+mu*mu);
  float pm = 0.3916 / pow(max(0.001,1.6084-1.56*mu),1.5);
  float end = aerial ? 48.0*x : pathEnd(0.0,y);
  vec3 T = vec3(1.0), L = vec3(0.0);
  for (int i=0;i<36;++i) {
    float f = float(i)/36.0;
    float ds = end*(2.0*f+1.0/36.0)/36.0;
    float t = end*f*f + 0.5*ds;
    float h = altitude(0.0,y,t);
    vec3 r; float m;
    vec3 k = airAt(h,r,m);
    vec3 tr = exp(-ds*k);
    if (!aerial) {
      vec2 uv = airCoord(h,(earth*ySun + t*mu)/(earth+h));
      vec3 single = textureLod(uTrans,uv,0.0).rgb * (pr*r + pm*m);
      vec3 higher = textureLod(uMulti,uv,0.0).rgb * (r+m);
      L += T * (single + higher) * (1.0-tr) / max(k,vec3(1e-8));
    }
    T *= tr;
  }
  if (aerial) { outColor = vec4(T,1.0); return; }
  L *= vec3(1.14,1.43,1.86);
  L *= mix(vec3(1.0),vec3(1.32,0.94,0.94),twilight);
  L += (1.0-T) * vec3(0.018,0.035,0.095) * night;
  L = mix(L,vec3(dot(L,vec3(0.23,0.68,0.09)))*vec3(0.82,0.91,1.04),uAir.y*0.92);
  L *= 1.0 - uAir.y*0.36;
  outColor = vec4(uEncoded > 0.5 ? sqrt(L/8.0) : L,1.0);
}`;

export const AIR_LOOKUP = `
vec3 skyRadiance(sampler2D atlas, vec3 d, vec3 sun, float encoded) {
  float az = dot(d.xz,sun.xz) * inversesqrt(max(1e-10,dot(d.xz,d.xz)*dot(sun.xz,sun.xz)));
  vec2 p = vec2(95.5*(1.0+clamp(az,-1.0,1.0)),95.0*sqrt(max(0.0,d.y)));
  vec3 L = textureLod(atlas,(p+0.5)/vec2(192,128),0.0).rgb;
  return encoded > 0.5 ? L*L*8.0 : L;
}
vec3 directLight(sampler2D atlas, float km) {
  return textureLod(atlas,vec2((0.5+191.0*clamp(km/12.0,0.0,1.0))/192.0,127.5/128.0),0.0).rgb;
}
`;
