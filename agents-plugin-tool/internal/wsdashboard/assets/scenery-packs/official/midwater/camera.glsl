uniform vec4 uBreach;   // x: camY (m, mean sea = 0), y: emergeEnergy, z: plungeEnergy, w: signed vel (m/s)
uniform vec4 uBreachT;  // x: emergeAge s, y: plungeAge s, z: emergeSeed, w: plungeSeed
// Dome-port framing follows altitude: pitch up and widen underwater,
// then level out and follow the above-water off-axis tilt.
vec4 bwCamera(){
  float deep = ss(0.0, 1.6, -uAltitude);
  return vec4(0.42 * ss(0.12, 1.0, deep), 1.0 + 0.25 * deep,
              0.14 * ss(0.5, 5.0, uAltitude), 0.5);
}
#define uCam bwCamera()
