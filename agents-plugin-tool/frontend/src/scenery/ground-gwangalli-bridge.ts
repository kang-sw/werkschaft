import { mulberry32 } from './math-utils.ts';
import type { Vec3 } from './types.ts';

export interface Structures {
  beam(a: Vec3, b: Vec3, width: number, depth: number, color: number, emission?: number): void;
  lamp(p: Vec3, color: number, size: number, power: number): void;
}

export const TOWERS: [Vec3, Vec3] = [[-558,0,1970],[-218,0,2660]];
const ivory = 0xf9faf3, shell = 0xebe9df, steel = 0x98abbd, ice = 0x99dbff;
const amber = 0xffad45, asphalt = 0x535764;

// Bearings follow the deck. Negative offsets on the transverse axis face the hillside.
export function buildBridge({ beam, lamp }: Structures) {
  const [start, end] = TOWERS;
  const span = Math.hypot(end[0]-start[0],end[2]-start[2]);
  const c = (end[0]-start[0])/span, s = (end[2]-start[2])/span;
  const p = (t: number, y: number, offset = 0): Vec3 =>
    [start[0]+t*c-offset*s,y,start[2]+t*s+offset*c];
  const side = 330;
  const deck = (t: number) => 59+3*Math.sin(t/span*Math.PI);

  for (const t of [0,span]) {
    beam(p(t,-1),p(t,8),26,69,0x696674);
    beam(p(t,8),p(t,10),24,62,shell,.42);
    for (const sign of [-1,1]) {
      const leg = (y: number, dx = 0, dz = 0) => p(t+dz,y,sign*(24-y*.038+dx));
      beam(leg(8),leg(169),10,11,ivory,1.01);
      for (const edge of [-1,1]) {
        beam(leg(9,edge*4.4,5.4),leg(169,edge*4.4,5.4),1.15,1.12,ice,1.62);
        beam(leg(9,edge*4.4,-5.4),leg(169,edge*4.4,-5.4),1.15,1.12,ivory,1.81);
      }
      beam(leg(167),leg(172),11.5,12,ivory,1.39);
      lamp(leg(172),0xff4733,12,1);
      lamp(leg(154),ivory,48,.43);
      lamp(leg(11),0xffd9a4,39,.72);
    }
    for (const [y,rise] of [[24,17],[124,20],[149,8]] as const) {
      const radius = 23-y*.038;
      const arch = (i: number) => p(t,y+rise*Math.sin(i*Math.PI/22),-radius*Math.cos(i*Math.PI/22));
      for (let i = 0; i < 22; i++) beam(arch(i),arch(i+1),6,6.7,shell,1.17);
    }
  }
  for (const t of [-side,span+side]) {
    beam(p(t,-1),p(t,deck(t)+5),47,51,0xc8b69d,.24);
    for (let h = 6; h < deck(t); h+=6) beam(p(t-23,h,-26),p(t+23,h,-26),1.3,1.6,amber,1.6);
    lamp(p(t,15,-27),amber,56,.65);
  }

  // Each pair of hangers supports a bay of the two-level Warren truss.
  for (const [begin,length,bays] of [[-side,side,24],[0,span,56],[span,side,24]] as const) {
    function cable(i: number, k: number) {
      const u = i/bays, t = begin+u*length;
      const v = begin === 0 ? Math.abs(2*u-1) : begin < 0 ? u : 1-u;
      const y = begin === 0 ? 79+85*v*v : 60+104*v*v;
      return p(t,y,k);
    }
    for (let i = 0; i < bays; i++) {
      const a = begin+i*length/bays, b = begin+(i+1)*length/bays;
      for (const dy of [-13,0]) beam(p(a,deck(a)+dy),p(b,deck(b)+dy),37,2.6,asphalt);
      for (const k of [-18,18]) {
        const post = (t: number, h: number) => p(t,deck(t)+h,k);
        beam(post(a,-13),post(b,-13),1.6,1.7,ice,1.39);
        beam(post(a,1.2),post(b,1.2),2,2,ivory,1.95);
        beam(post(a,-13),post(b,0),1.46,1.5,ivory,1.41);
        beam(post(a,0),post(b,-13),1.2,1.2,steel,.97);
        beam(cable(i,k),cable(i+1,k),2.2,2.2,ivory,1.62);
        beam(post(a,0),cable(i,k),.92,.92,ice,.94);
        lamp(post(a,2),i%4 ? ice : ivory,14,.6);
        lamp(cable(i,k),ivory,7,.61);
      }
    }
  }
  // Continuous viaducts curve away towards the coast at either anchorage.
  for (const sign of [-1,1]) {
    const t = sign < 0 ? -side : span+side;
    const run = (i: number, y: number, cross = 0): Vec3 => {
      const [x,,z] = p(t,0,cross);
      return [x+sign*i*(18+(sign < 0 ? 1.5 : -.24)*i),Math.max(14,deck(t)-i*1.05)+y,
        z+(sign < 0 ? -12*i+.96*i*i : 31*i)];
    };
    for (let i = 0; i < 39; i++) {
      beam(run(i,-2),run(i+1,-2),33,4,steel);
      if (!(i%2)) {
        const [x,,z] = run(i,0);
        beam([x,0,z],run(i,-3),6,11,0xbdbfc3,.09);
      }
      for (const k of [-15,15]) {
        beam(run(i,0,k),run(i+1,0,k),1.3,1.3,steel,.72);
        lamp(run(i,3,k),ice,13,.91);
      }
    }
  }
}

export function motorway(x: number) {
  return 1075 - 99*Math.sin(x*.00335+.37);
}
function ramp(t: number): Vec3 {
  const x = -710+476*Math.sin(t*1.79);
  return [x,22+10*t,750+(motorway(x)-750)*t];
}

export function roadDistance(x: number, z: number) {
  const t = Math.max(0,Math.min(1,(z-750)/(motorway(x)-750)));
  return Math.min(Math.abs(z-motorway(x)), Math.abs(x-ramp(t)[0])/Math.hypot(1,2.13*Math.cos(t*1.79)));
}

export function buildExpressway({ beam, lamp }: Structures) {
  const rand = mulberry32(1976);
  function road(route: (t: number)=>Vec3, steps: number, width: number) {
    const at = (i: number, lane: number, dy: number): Vec3 => {
      const t = i/steps, [x,y,z] = route(t), [a,,b] = route(t+.0001);
      const d = lane/Math.hypot(a-x,b-z);
      return [x-(b-z)*d,y+dy,z+(a-x)*d];
    };
    for (let i=0; i<steps; i++) {
      beam(at(i,0,-1.4),at(i+1,0,-1.4),width,3,asphalt);
      if (i%5 === 0) {
        for (const k of [-.32,.32]) {
          const a = at(i,width*k,-3);
          beam([a[0],0,a[2]],a,3,3,0xa09a93,.12);
        }
        beam(at(i,-width*.46,-4),at(i,width*.46,-4),4,2,0xaca597,.18);
      }
      for (const k of [-1,1]) {
        const edge = width*.49*k;
        beam(at(i,edge,0),at(i+1,edge,0),.8,1.8,0xf3d9b2,.62);
        for (const lane of [.105,.29]) {
          const hue = k > 0 ? 0xff4323 : 0xffecb8;
          beam(at(i,lane*width*k,.27),at(i+1,lane*width*k,.27),1.21,.29,hue,1.13+rand()*.98);
          if (rand()<.59) {
            const o = i+.25*rand();
            beam(at(o,lane*width*k,.73),at(o+.44,lane*width*k,.73),1.87,1.23,
              rand()<.5 ? 0x455162 : 0xeceef4);
            lamp(at(o+.23+k*.22,lane*width*k,1.24),hue,6,.86);
          }
        }
        if (!(i%3)) {
          beam(at(i,edge,0),at(i,edge,8),.26,.26,steel);
          lamp(at(i,edge,8),amber,21,1.23);
          lamp(at(i,edge,1),amber,23,.79);
        }
      }
    }
  }
  road(t => { const x = t*1920-960; return [x,32,motorway(x)]; },192,24);
  road(ramp,89,17);
}
