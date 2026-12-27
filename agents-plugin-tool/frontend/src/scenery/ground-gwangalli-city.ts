import { createNoise2D, fbm2D, mulberry32, smoothstep, TAU } from './math-utils.ts';
import { buildBridge, buildExpressway, motorway, roadDistance } from './ground-gwangalli-bridge.ts';
import { EYE } from './ground-gwangalli-shaders.ts';
import { barges } from './ground-gwangalli-fireworks.ts';
import type { Vec3 } from './types.ts';

const noise = createNoise2D(761);
const bell = (x: number) => Math.exp(-x*x);
export const beach = (x: number) => 1585-96*bell((x+213)/402)+182*bell((x-600)/318);
export const headland = (x: number) => 4100-1620*smoothstep(295,1060,x)
  +121*Math.sin(x*.005)-101*bell((x-642)/113);

function ridge(x: number, z: number) {
  const near = 388*bell((x+560)/1560)*bell((z-5380)/880);
  const peak = 512*bell((x-2450)/1680)*bell((z-6140+x*.16)/1100);
  const back = (532+146*Math.sin(.0021*x))*bell((z-7470)/1170);
  const relief = fbm2D(noise,x*.0014,z*.0017,6);
  // The first waterfront row must meet the top of the six-metre seawall.
  // Otherwise the bay shows through under the hill behind the promenade.
  return 6 + Math.max(near,peak,back)*(1+relief*.41)
    *smoothstep(4320,4830,z) + smoothstep(2880,4430,z)*smoothstep(0,193,z-headland(x))*Math.max(0,48+79*relief);
}

export function buildCoast(mirror = false) {
  const vertices: number[] = [], indices: number[] = [];
  function grid(nx: number, nz: number, width: number, far: boolean) {
    const shoreRows = 8, inlandStride = far && !mirror ? 4 : 1;
    const rows = shoreRows+(nz-shoreRows)*inlandStride;
    for (let i=0; i<=nx; i++) {
      const x = width*(i/nx-.5);
      const start = far ? headland(x) : beach(x);
      const step = (10200-start)/rows;
      for (let j=0; j<=nz; j++) {
        // Keep full detail at the seawall. Inland, keep the highest
        // apparent point in each four-row strip to preserve the skyline.
        const stride = j>shoreRows ? inlandStride : 1;
        const row = shoreRows+1+(j-shoreRows-1)*stride;
        let z = far ? start+row*step : start-(j===nz ? 1400 : j*10);
        let y = far ? ridge(x,z) : Math.min(5,j*1.3);
        for (let t=1;t<stride;t++) {
          const depth=start+(row+t)*step, h=ridge(x,depth);
          if ((h-EYE)*z>(y-EYE)*depth) { y=h; z=depth; }
        }
        const k = vertices.length/6;
        const dx = far ? ridge(x-7,z)-ridge(x+7,z) : 0;
        const dz = far ? ridge(x,z-7)-ridge(x,z+7) : j < 4 ? 1.8 : 0;
        vertices.push(x,y,z,dx,14,dz);
        if (i && j) indices.push(k,k-1,k-nz-1, k-1,k-nz-2,k-nz-1);
      }
    }
  }
  if (mirror) grid(160,54,13200,true);
  else {
    grid(256,64,13200,true);
    // The four rows of sloping sand meet one flat plain under the city.
    grid(230,5,2560,false);
  }
  return { vertices: new Float32Array(vertices), indices: new Uint16Array(indices) };
}

// A short stem and a solid crown. The fragment shader trims the tips of
// the octahedron to give each cluster a different, rounded outline.
export function buildBayTree() {
  return {
    vertices:new Float32Array([
      .73,.61,0, 1,0,0,1,    0,.61,.73, 0,0,1,1,
      -.73,.61,0, -1,0,0,1,  0,.61,-.73, 0,0,-1,1,
      0,1.28,0, 0,1,0,1,     0,-.06,0, 0,-1,0,1,
      -.036,0,0, -1,0,0,0,   .036,0,0, 1,0,0,0,   0,.45,0, 0,1,0,0,
    ]),
    indices:new Uint16Array([
      0,1,4, 1,2,4, 2,3,4, 3,0,4,
      0,1,5, 1,2,5, 2,3,5, 3,0,5,
      6,7,8,
    ]),
  };
}

export function buildBusan() {
  const street = mulberry32(475);
  const lots = mulberry32(614), detail = mulberry32(927), rand = mulberry32(1705);
  const stone = [0xe9ddd2,0xbfb5ae,0xd4d0ca,0x94989d,0xc3bfb1,0xa08c79,0xe7e6e4];
  const glass = [0x3d586c,0x305174,0x62818a,0x4e5666,0x7394a7,0x386d7c];
  const roof = [0x4d8179,0x8c969a,0xa29b86,0x375862,0x567c72];
  const neon = [0xff505b,0xff9751,0x619aff,0x73fcff,0xffe8b4,0xff498b,0xffffed];
  const pick = (colors: number[]) => colors[Math.floor(detail()*colors.length)]!;
  const buildings: number[] = [], beams: number[] = [], lights: number[] = [], trees: number[] = [];
  // Only structures beyond the beach have a visible reflection. Keep the
  // bridge and illuminated facades, skipping roof details and balcony trim.
  const reflectedBuildings: number[] = [], reflectedBeams: number[] = [], reflectedLights: number[] = [];
  function lamp(p: Vec3, color: number, size: number, power: number) {
    lights.push(...p,color,size,power);
    if (p[2]>beach(p[0])) reflectedLights.push(...p,color,size,power);
  }
  function beam(a: Vec3,b: Vec3,w: number,d: number,color: number,emission = 0) {
    beams.push(...a,w,...b,d,color,emission);
    if (a[2]>beach(a[0])) reflectedBeams.push(...a,w,...b,d,color,emission);
  }
  buildBridge({ beam,lamp });
  buildExpressway({ beam,lamp });

  function building(x: number, z: number, w: number, d: number, h: number, angle: number, kind: number) {
    const y = z > 2300 ? ridge(x,z) : 5;
    const c = Math.cos(angle), s = Math.sin(angle);
    const point = (dx: number, dy: number, dz: number): Vec3 => [x+c*dx-s*dz,y+dy,z+s*dx+c*dz];
    function block(dx: number, dy: number, dz: number, width: number, height: number, depth: number,
      color: number, material = 0, cap = color) {
      const site = point(dx,dy,dz), id = detail();
      buildings.push(...site,material,width,height,depth,id,c,s,color,cap);
      if (z>2300 && material) reflectedBuildings.push(...site,material,width,height,depth,id,c,s,color,cap);
    }
    const tower = kind>1, color = pick(kind>=3 ? glass : stone);
    const trim = pick(stone);
    block(0,-4,0,w,h+4,d,color,kind,tower ? trim : pick(roof));
    if (z > 3360 && h < 76) return;
    if (tower) {
      // The waterfront apartment blocks have projecting lift cores and
      // balcony runs. Marine City's glazed towers step back at the crown.
      block(-.32*w,-1,-.5*d,w*.165,h+3,2.7,trim);
      block(.44*w,0,-.5*d,w*.091,h+1,1.78,trim);
      if (kind===2) {
        for (let j=h-2; j>7; j-=3.2) block(.105*w,j,-.53*d,w*.58,.48,d*.087,trim);
        block(.09*w,0,.45*d,w*.42,h+4,.24*d,trim,2);
      } else {
        const spacing = kind===4 ? 6 : 11;
        for (let t=-.46*w; t<.49*w; t+=spacing) block(t,0,-d*.5,1.03,h+1,1.4,trim);
        if (kind===4) {
          for (let j=0; j<3; j++) block(-w*j*.044,h+j*9,0,w*(.92-j*.17),9,d*.91,color,3);
          block(-w*.2,0,0,2.7,h+36,d*1.06,trim);
        }
      }
      block(0,h-2,0,w+.98,1.24,d+1.3,trim);
      if (detail()<.38 || kind===4) {
        const hue = pick(neon), line = kind===4 ? h+26 : h;
        const a = point(-.48*w,line,-d*.52), b = point(kind===4?.21*w:.46*w,line,-d*.52);
        beam(a,b,1.74,1.5,hue,1.6);
        lamp(a,hue,14,.46);
      }
      lamp(point(-w*.36,h+(kind===4?36:3),0),0xff252a,6.2,1.5);
    }
    if (z<1800) {
      // Separate shop fronts on the podium, awnings and a service core.
      const length = tower ? w*.92 : w*(.48+.29*street());
      const side = tower ? 0 : (street()-.5)*(w-length);
      const levels = tower ? 12 : 4+3*street();
      block(side,0,-.38*d,length,levels,.45*d,trim,1);
      block(side,levels,-.38*d,length+.76,.65,.45*d+1.2,trim);
      block(.36*w,0,.19*d,w*.23,h*.87,d*.71,trim,2);
      for (const k of [-1,1]) {
        block(0,h,k*.484*d,w,1,.57,trim);
        block(k*.493*w,h,0,.57,1,d,trim);
      }
      if (street()<.44) {
        const hue = street()<.48 ? 0xfe6a40 : 0x73affe;
        beam(point(.46*w,3,-.54*d),point(.46*w,Math.min(h,21),-.54*d),1.41,1.62,hue,1.36);
        lamp(point(.46*w,9,-.56*d),hue,16,.74);
      }
      if (tower) {
        for (const side of [-1,1]) {
          const foot = point(.39*w*side,1,-.56*d);
          beam(foot,point(.39*w*side,h*.54,-.56*d),1.41,1.32,0xaac9d4,.374);
          lamp(foot,0x94ccff,28,.78);
        }
      }
    }
    const top = kind===4 ? h+27 : h;
    const lift = tower ? 5 : 2.8;
    const core = (street()-.5)*.41*w;
    block(core,top,.09*d,w*.35,lift,d*.44,trim);
    block(core,top+lift,.09*d,w*.38,.47,d*.47,pick(roof));
    for (let j=0; j<3; j++) block((detail()-.5)*w*.8,top,-.34*d,
      1.25+detail()*1.62,.86+detail()*1.74,1.89,pick(stone));
    if (z<1670 && detail()<.72) {
      const hue = pick(neon);
      beam(point(-.36*w,5,-d*.53),point(.34*w,5,-d*.53),.89,2.04,hue,1.37);
      lamp(point(0,5,-d*.57),hue,12,.64);
    }
  }

  // Overlapping ridges rear up beyond a lower, continuous waterfront.
  for (let z=2540; z<5330; z+=58) {
    for (let x=-z*.65; x<z*.65; x+=56) {
      if (z < headland(x)+44 || ridge(x,z)>178 || lots()<.19) continue;
      if (x>724 && x<1460 && z<3100) continue;
      if (z<4260 && Math.abs(x-(z-2910)*.28+70)<115) continue;
      const h = (21+lots()**3*117)*(z>4360?.41:1);
      building(x,z,22+lots()*19,18+lots()*17,h,.17+.41*Math.sin(z*.004),h>83 ? 2 : 1);
      if (lots()<.53) lamp([x,ridge(x,z)+5,z-21],pick(neon),16,.95);
    }
  }
  for (const [x,z,h,w] of [
    [816,2970,224,56],[898,2881,314,69],[980,2845,269,61],[1062,2780,192,50],
    [1247,2628,241,62],[1322,2674,322,61],[1396,2653,281,55],[1192,2802,145,53],
    [1052,2665,139,57],[1179,2626,106,41],[1290,2940,184,61],
  ] as const) building(x,z,w,w*.76,h,-.47+lots()*.43,4);

  // Streets change scale between the near commercial neighbourhood,
  // Gwangan apartments and the beach hotels.
  for (let row=0; row<17; row++) {
    const z = 621+row*53;
    const streetZ = z-26;
    const span = z*.67;
    beam([-span,5.08,streetZ],[span,5.08,streetZ],9,.18,0x555762,.13);
    for (let x=-span; x<span; x+=9) {
      beam([x,5.21,streetZ],[x+4,5.21,streetZ],.27,.07,0xe8e6df,.51);
      if (street()<.54) {
        const edge = street()>.5 ? 1 : -1;
        const point = (t: number,dy:number): Vec3 => [x+t,dy+5.16,streetZ+edge*2.16];
        beam(point(0,.68),point(4,.68),1.9,1.24,street()>.57?0xe6e9ef:0x42566c);
        lamp(point(2+edge*2.1,.84),edge>0?0xffe19e:0xff3f28,5,1.23);
      }
      if (street()<.25) {
        beam([x,5,streetZ-5],[x,12,streetZ-5],.23,.26,0x53545b);
        lamp([x,12,streetZ-5],0xffc469,14+street()*9,1.17);
      }
    }
    for (let x=-z*.63; x<z*.63; x+=49) {
      if (z>beach(x)-68 || (Math.abs(x+208)<63 && Math.abs(z-1441)<26)) continue;
      if (roadDistance(x,z)<45 || lots()<.12) {
        for (let j=0;j<8;j++) {
          const u=x+(street()-.5)*41, v=z+street()*36-18;
          if (roadDistance(u,v)>13) trees.push(u,4,v,7+street()*10,street(),street());
        }
        continue;
      }
      const open = x < -135 && z<1180;
      const apartment = row===12 && x<68 && x> -590;
      const high = !open && !(x< -80 && z>=1250);
      const height = apartment ? 86+lots()*35 : high && lots()<.167 ? 57+lots()*101 : 10+lots()*24;
      const kind = height<52 ? 1 : apartment || lots()<.28 ? 2 : 3;
      const angle = apartment ? -.13 : .34*Math.sin(.006*x+.003*z)+.17*lots();
      building(x,z,apartment ? 40 : 25+lots()*10,22+lots()*9,height,angle,kind);
      lamp([x,11,z-22],pick(neon),12+rand()*9,1.39);
      if (!apartment) {
        for (let j=0; j<4; j++) trees.push(x+20,4.6,z+j*9-14,4+street()*6,street(),street());
      }
    }
  }
  for (const far of [false,true]) {
    const coast = far ? headland : beach;
    for (let x=far?-2810:-1110; x<(far?2700:1120); x+=13) {
      const a = coast(x), b = coast(x+13), dy = far ? 6 : 4;
      beam([x,dy-3,a],[x+13,dy-3,b],5,6,0xc9bca5,.08);
      lamp([x,dy+2,a],rand()>.21 ? 0xffbd74 : 0xb0e6ff,13+rand()*17,.81+rand()*.93);
      if (!far) {
        beam([x,dy,a],[x,dy+3,a],.31,.31,0x877874);
        lamp([x,9,motorway(x)-32],0xffa949,14,.62);
      }
    }
  }
  // A small wheel behind the beach promenade.
  const wheel = (i: number): Vec3 => [-208+44*Math.cos(i*TAU/48),51+44*Math.sin(i*TAU/48),1441];
  for (let i=0; i<48; i++) {
    beam(wheel(i),wheel(i+1),1.01,1.03,0xddd5c9,.23);
    if (i%2) {
      beam([-208,51,1441],wheel(i),.49,.48,0xd5d4ca,.19);
      const [x,y,z] = wheel(i);
      beam([x-1.64,y-1,z],[x+1.64,y-1,z],2,2.8,0xe34c4d,.36);
      lamp(wheel(i),0xff7663,6,.82);
    }
  }
  for (const side of [-1,1]) beam([-208+side*19,5,1439],[-208,51,1441],2,2,0xe4f0f4,.25);
  for (const [x,z] of barges) {
    beam([x-13,.58,z],[x+13,.58,z],9,1.78,0x515064);
    lamp([x,2,z],0xf7765a,10,1.14);
  }
  // Small clusters on the hills, roadside plantings, and the beachfront park.
  for (let i=0; i<435; i++) {
    const far = i<220;
    const x = (rand()-.5)*(far ? 5650 : 1620);
    const z = far ? 4750+rand()*610 : i<300 ? beach(x)-41 : motorway(x)+(rand()<.5 ? -27 : 28);
    for (let j=0; j<6; j++) {
      const u = x+rand()*39, v = z+rand()*12;
      if (!far && roadDistance(u,v)<14) continue;
      trees.push(u,far ? ridge(u,v)-4 : 4,v,(far ? 13 : 5)+rand()*9,rand(),rand());
    }
  }
  return { buildings:new Float32Array(buildings), beams:new Float32Array(beams),
    lights:new Float32Array(lights), trees:new Float32Array(trees),
    mirror:{ buildings:new Float32Array(reflectedBuildings), beams:new Float32Array(reflectedBeams),
      lights:new Float32Array(reflectedLights) } };
}
