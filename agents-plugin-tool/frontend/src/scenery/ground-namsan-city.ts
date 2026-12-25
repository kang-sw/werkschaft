import { mulberry32 } from './math-utils.ts';
import { hill, park, pathDistance, street, SUMMIT } from './ground-namsan-land.ts';

// Facade families. All parts, down to condenser boxes, use the same solid
// prism. The final field is the material of the horizontal roof.
const HOUSE = 1, FLATS = 2, OFFICE = 3, GLASS = 4, FIN = 5;
const paint = [0xf7ead3,0xe6d6b4,0xf3f1ea,0xb47762,0x955949,0x824f49,0xf3ceb2,0xceccbe,0xb7c9c4];
const decks = [0x96bcb0,0x589988,0xabbca4,0xb8ac97,0xb7aea3,0xe5dbca,0x959ba0];
const business = [0xdad5c6,0xedebe4,0xada69c,0x8a7775,0xa9b9c3,0xe7ddce,0x737d89];
const curtain = [0x376588,0x335061,0x4a6177,0x233c53,0x76858d,0x506678,0x1e3d52];

export function buildCity() {
  const random = mulberry32(9221), detailRandom = mulberry32(462);
  const pick = (colors: number[]) => colors[Math.floor(random()*colors.length)]!;
  const blocks: number[] = [], roofs: number[] = [], trees: number[] = [];
  function part(x: number, y: number, z: number, w: number, h: number, d: number, angle: number,
    type: number, color: number, roof = color, dst = blocks) {
    dst.push(x,y,z,type, w,h,d,random(), Math.cos(angle),Math.sin(angle),color,roof);
  }
  function tree(x: number, z: number, height: number) {
    trees.push(x,street(x,z)-.5,z,height,random(),random(),random(),random());
  }
  function building(x: number, z: number, w: number, d: number, h: number, angle: number, type: number, color: number) {
    const y = street(x,z), top = y+h, c = Math.cos(angle), s = Math.sin(angle);
    const home = type === HOUSE, deck = home ? pick(decks) : 0xb8b9b2;
    part(x,y-3,z,w,h+3,d,angle,type,color,deck);
    function detail(dx: number, dz: number, width: number, depth: number, height: number,
      tint: number, lift = 0, material = 0) {
      part(x+c*dx-s*dz,top+lift,z+s*dx+c*dz,width,height,depth,angle,material,tint);
    }
    if (type === FLATS || home && detailRandom() < .48) {
      // A stack of concrete balcony slabs interleaved with the windows.
      const width = w*(type === FLATS ? .36 : .57);
      const side = (detailRandom()-.5)*(w-width)*.9;
      const floors = Math.round((h+3)/3.04);
      for (let i = 1; i < floors; i++) {
        const lift = -i*(h+3)/floors;
        detail(side,-d*.5-.52,width,1.22,.27,0xe5ded2,lift);
        detail(side,-d*.5-1.056,width,.16,.81,detailRandom()<.52 ? 0xb0ac9e : 0x797f82,lift+.12);
      }
    }
    if (home && random() < .175) {
      const tile = pick([0xc25a37,0x6a6870,0xb04928,0x50697d,0xc96e42]);
      part(x,top-.04,z,w+.86,1.4+random()*1.7,d+.86,angle,7,tile,tile,roofs);
      return;
    }
    if (z > 2450) return;
    if (home && detailRandom() < .51) {
      const tint = pick(decks);
      detail(.17*w,-d*.5-.75,.53*w,1.81,.21,tint,-h+3);
    }
    const lip = home ? .32 : .65;
    detail(0,-.5*d+lip/2,w,lip,lip*1.45,color);
    detail(-.5*w+lip/2,0,lip,d,lip*1.45,color);
    if (home) {
      detail(.5*w-lip/2,0,lip,d,lip*1.45,color);
      detail(0,.5*d-lip/2,w,lip,lip*1.45,color);
    }
    const core = home ? 3.3 : Math.min(d*.44,w*.4);
    const cx = (random()-.5)*w*.43, cz = d*.16;
    detail(cx,cz,core,core*.85,home ? 2.45 : 3+random()*5,home ? color : pick(business));
    const count = home ? 2+Math.floor(3*random()) : 5;
    if (!home) {
      for (let i = 0; i < 2; i++) {
        const dx = (i ? 1 : -1)*.39*w;
        detail(dx,.34*d,1.66,1.48,3.86,0x818382);
        detail(dx,.34*d,1.86,1.68,.26,0xeeeeec,3.86);
      }
    }
    for (let i = 0; i < count; i++) {
      const size = (home ? 1 : 2.6)*(.65+.6*random());
      detail(((i+.5)/count-.5)*.68*w,-d*(.15+.14*random()),size,size*.9,size*.8,
        pick([0x626b72,0xe5e2d8,0xebece9,0x86a5af]));
    }
    if (random() < .48) detail(-.31*w,.34*d,.17,.17,2+4*random(),0x646975);
    if (!home && h > 30) {
      const setback = detailRandom();
      if (setback < .54) {
        for (let i = 0; i < 3; i++) {
          detail(-.375*w,-d*.24,w*.155,d*.22,1.75,pick(business),1.75*i);
        }
      }
      if (type === GLASS || type === FIN) {
        const spacing = type === FIN ? 6.5 : 14;
        for (let dx = -w/2; dx < w*.5; dx += spacing) {
          detail(dx,-d*.5,1.1,1.38,h+1.4,type === FIN ? 0xd7d2c6 : 0x566575,-h);
        }
      }
      if (type === OFFICE || type === GLASS && setback > .42) {
        for (let i = 1; i < h/8; i++) detail(0,0,w+.78,d+.76,.48,0xbfb9ad,-8*i);
      }
      // Projecting cornices, a service riser on one end and a setback penthouse.
      detail(0,0,w+.8,d+.8,1.25,pick(business),-2.4);
      if (random() < .67) {
        const side = (random() < .5 ? -1 : 1)*w*.39;
        detail(side,-d*.5,w*.13,1.9,h+1,pick(business),-h);
      }
      if (random() < .52) detail(0,0,w*.86,d*.8,4,pick(business),.05,OFFICE);
    }
  }

  // Street frontages of the central business district. Irregular setbacks
  // leave glimpses of the intervening streets and the ridge between towers.
  // x, z, frontage, depth, height, bearing, facade, cladding
  const towers = [
    [-360,1190,35,25,56,.23,FIN,0xc6a88c],[-283,1150,43,31,43,-.14,OFFICE,0xc3b6ae],
    [-203,1080,24,24,40,-.33,OFFICE,0xe6d5ad],[-169,1120,30,26,83,.56,GLASS,0x728792],
    [-108,1100,39,30,78,-.17,OFFICE,0xc2c8bc],[-55,1130,53,32,28,.16,OFFICE,0xbdc1ba],
    [6,1100,36,31,49,-.041,GLASS,0x183549],[55,1145,24,28,39,.28,OFFICE,0xd9cfc5],
    [102,1125,21,23,46,-.42,OFFICE,0xefe7d9],[182,1140,35,29,29,-.31,OFFICE,0xe6ddd4],
    [308,1120,32,28,45,.26,FIN,0xe1d7c9],
    [-410,1510,31,45,94,.37,FIN,0xbab8bf],[-342,1520,56,46,107,-.06,FIN,0xcfcac5],
    [-286,1480,50,33,82,-.11,OFFICE,0xc4c4bd],[-233,1505,31,38,78,-.32,FIN,0xf5f3e9],
    [-158,1470,33,39,88,.48,GLASS,0x3f576a],[-80,1485,43,32,86,.19,GLASS,0x436478],
    [0,1500,41,33,57,-.16,GLASS,0x2970a0],[74,1500,29,30,89,.1,OFFICE,0xc1c4ce],
    [168,1490,56,45,96,.574,GLASS,0x363a49],[233,1530,42,46,68,.06,OFFICE,0xc4b8a0],
    [294,1530,36,30,95,-.09,FIN,0xc5c4bd],[364,1480,53,34,100,.21,OFFICE,0x996969],
    [453,1510,38,31,60,-.45,FIN,0xecebe4],
  ] as const;
  for (const [x,z,w,d,h,a,type,color] of towers) building(x,z,w,d,h,a,type,color);
  for (let row = 0; row < 16; row++) {
    const z = 1213+row*124;
    if (Math.abs(z-1500) < 91) continue;
    for (let x = -z*.56; x < z*.56;) {
      const w = 24+39*random(), d = 21+random()*35;
      const high = row >= 4 && random() < .235;
      const h = (high ? 57+random()*54 : 15+random()*(row ? 57 : 29))
        * (row > 7 ? .67 : 1) * (Math.sin(x*.023+row*.28) > .5 ? .65 : 1);
      const style = random() < .39 ? GLASS : random() < .48 ? FIN : OFFICE;
      building(x+w/2,z+28*(random()-.5),w,d,h,.75*(random()-.5),style,pick(style === GLASS ? curtain : business));
      x += w+10+23*random();
    }
  }
  // Outlying apartment districts through the gaps either side of the hill.
  for (let row = 0; row < 9; row++) {
    const z = 3710 + 625*row;
    for (let x = -.53*z; x < z*.53; x+=42+random()*53) {
      if (Math.abs(x)<1060 && z<5680) continue;
      const h = 37+random()*64+(random() < .11 && row > 3 ? 46+random()*94 : 0);
      part(x,-4,z+random()*180,21+random()*26,h,29+random()*26,.76*random(),FLATS,pick(business));
    }
  }

  // Apartments along the two sides, with narrow alley lots in between.
  const apartments = [
    [-170,585,31,24,32,.23],[-127,619,29,21,39,-.22],[-89,650,23,20,36,-.21],
    [-191,679,36,23,28,.28],[-143,694,31,26,30,.32],[-104,719,24,24,25,-.05],
    [194,695,27,16,41,.45],[232,702,29,19,38,.35],[270,719,27,18,35,.41],
    [228,799,24,22,34,.52],[266,808,25,21,43,.48],[305,812,26,24,39,.45],
  ] as const;
  for (const [x,z,w,d,h,a] of apartments) building(x,z,w,d,h,a,FLATS,pick(paint.slice(0,3)));

  for (let row = 0; row < 32; row++) {
    const z0 = 376 + row*21;
    for (let x0 = -z0*.53; x0 < z0*.53;) {
      const step = 14+random()*10;
      const x = x0+step/2, z = z0+3*(random()-.5)+3*Math.sin(x0/64+row*.4);
      x0 += step + (random() < .18 ? 5 : 0);
      const distance = pathDistance(x,z);
      if (apartments.some(([ax,az,w,d]) => Math.abs(x-ax) < .5*w+10 && Math.abs(z-az)<.5*d+10)) continue;
      if (distance > -44 && distance < 31 || park(x,z) > .3 || random() < .11) {
        if (distance > -11 && distance < 9) continue;
        for (let i = 0; i < 7; i++) {
          const tx = x+17*(random()-.5), tz = z+18*(random()-.5);
          const side = pathDistance(tx,tz);
          if (side < -12 || side > 7) tree(tx,tz,side < 0 ? 6+random()*9 : 4+random()*6);
        }
        continue;
      }
      const h = (2+Math.floor(random()*(z > 824 ? 6 : 4)))*3.1;
      const angle = .33*Math.sin(x*.026+z*.042)+.31*(random()-.5);
      building(x,z,step-3.6-random()*2,11+random()*5,h,angle,h>17?OFFICE:HOUSE,pick(paint));
      if (random() < .62) tree(x,z-9,6+random()*8);
      if (row%2 === 1) {
        part(x+3,1,z-9.2,.14,5,.14,0,0,0x343b49);
        part(x+3,6,z-9.2,.68,.46,.68,0,6,0xffdf9a);
      }
    }
  }
  // Smaller shops fill the frontage between the towers and office courts.
  for (let row = 0; row < 6; row++) {
    const z = 1050+row*125;
    for (let x = -.51*z; x < .51*z; x += 23+random()*15) {
      const h = 10+random()*20;
      building(x,z+random()*9,14+random()*8,14+random()*9,h,.53*(random()-.5),h < 17 ? HOUSE : OFFICE,pick(paint));
    }
  }
  // Saplings in the verge at the foot of the stonework.
  for (let i = 0; i < 3400; i++) {
    const x = random()*400-145, z = 430+random()*478;
    const distance = pathDistance(x,z);
    if (distance > 4 && distance < 19) tree(x,z,3.6+6*random());
  }
  // Individual coppices interrupt the ridgeline and cast small silhouettes
  // over the denser woodland represented by the terrain material below.
  for (let i = 0; i < 1550; i++) {
    const x = random()*1650-815, z = 4140+random()*513;
    const y = hill(x,z);
    if (y < 42 || Math.hypot(x-SUMMIT[0],z-SUMMIT[1]) < 37) continue;
    trees.push(x,y-3.5,z,6+random()*9,random(),random(),random(),random());
  }
  return { blocks: new Float32Array(blocks), roofs: new Float32Array(roofs), trees: new Float32Array(trees) };
}

// Unit facade quads with separate normals for each side. A hip roof has
// two sloping trapezoids and triangular gables.
export function prism(hip: boolean) {
  const vertices: number[] = [], indices: number[] = [];
  for (const [x,z] of [[0,-1],[1,0],[0,1],[-1,0]] as const) {
    const k = vertices.length/6;
    for (const h of [0,1]) for (const s of [-1,1]) {
      const dx = (x-z*s)*.5, dz = (z+x*s)*.5;
      vertices.push(hip && h ? dx*.58 : dx,h,hip && h ? 0 : dz,x,hip ? 2 : 0,z);
    }
    indices.push(k,k+1,k+2);
    if (!hip || z) indices.push(k+2,k+1,k+3);
  }
  if (!hip) {
    for (const y of [0,1]) {
      const k = vertices.length/6;
      for (const z of [-.5,.5]) for (const x of [-.5,.5]) vertices.push(x,y,z,0,y*2-1,0);
      indices.push(k,k+1,k+2,k+2,k+1,k+3);
    }
  }
  return { vertices: new Float32Array(vertices), indices: new Uint16Array(indices) };
}
