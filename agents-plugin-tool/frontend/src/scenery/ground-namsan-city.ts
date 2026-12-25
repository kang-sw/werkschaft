import { createNoise2D, mulberry32, TAU } from './math-utils.ts';
import { hill, park, pathDistance, street, SUMMIT } from './ground-namsan-land.ts';

// Width, depth and storey counts use a separate stream from the fittings
// so adding a vent does not move an entire neighbourhood.
const HOUSE = 1, FLATS = 2, OFFICE = 3, GLASS = 4, FIN = 5;
const plaster = [0xe2dccf,0xc7c3b8,0xede9e1,0xcfcabc,0xd6c9b0,0xc4b7aa];
const paint = [...plaster,0x996f60,0x865953,0xa77d6f,0x735251,0x80695d,0x8c624f,0xabbdb0,0x9caba9,0xcab9ad];
const decks = [0x4a8c78,0x3c755e,0x759884,0x518774,0x988f7e,0x989487,0xc0b7a4,0x727978];
const business = [0xdad5c6,0xedebe4,0xada69c,0x8a7775,0xa9b9c3,0xe7ddce,0x737d89];
const curtain = [0x376588,0x335061,0x4a6177,0x233c53,0x76858d,0x506678,0x1e3d52];
const tile = [0xad6949,0x656464,0x854b38,0x41596d,0x934b34,0x584a45];
const tarp = [0x4b7887,0x437462,0x586579,0xb29e7d];

export function buildCity() {
  const random = mulberry32(9221), detailRandom = mulberry32(462), palette = mulberry32(5240);
  const district = createNoise2D(237);
  const pick = (colors: number[]) => colors[Math.floor(palette()*colors.length)]!;
  const blocks: number[] = [], roofs: number[] = [], trees: number[] = [], tanks: number[] = [];
  const glass: number[] = [];
  function part(x: number, y: number, z: number, w: number, h: number, d: number, angle: number,
    type: number, color: number, roof = color, dst = blocks) {
    dst.push(x,y,z,type, w,h,d,palette(), Math.cos(angle),Math.sin(angle),color,roof);
    if (type === GLASS) glass.push(...dst.slice(-12));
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
    if (type === FLATS || home) {
      const balcony = type === FLATS || detailRandom() < .52;
      const width = w*(.28+.32*detailRandom());
      const side = (detailRandom()-.5)*(w-width)*.94;
      const floors = Math.round((h+3)/3.04);
      const pier = pick(plaster), rail = pick([0x989990,0xc2bfb5,0x6d7e88,0x949187]);
      if (type === FLATS) {
        // Recessed balconies next to a solid stair tower, narrow kitchen
        // windows on the return, and a contrasting strip below the cap.
        const edgeX = (side > 0 ? -.424 : .424)*w;
        detail(edgeX,-d*.5,w*.121,1.26,h+1.13,pier,-h);
        detail(edgeX,-d*.5-.65,w*.047,.18,h*.9,0x636365,-h*.94);
        detail(0,0,w+.92,d+.9,.71,pier,-1.24);
        for (const edge of [-1,1]) detail(side+edge*width*.5,-d*.5-.59,.44,1.49,h+.6,pier,-h);
      }
      for (let i = 1; i < floors-1; i++) {
        const lift = -i*(h+3)/floors;
        if (balcony && (type === FLATS || detailRandom() > .21)) {
          detail(side,-d*.5-.52,width,1.22,.26,pier,lift);
          detail(side,-d*.5-1.056,width,.16,.83,rail,lift+.11);
          detail(side,-d*.5-1.056,width,.2,.09,pier,lift+1.04);
        }
        if (detailRandom() < .56) {
          // Exterior condenser unit, on the side opposite the balcony.
          detail((side > 0 ? -.35 : .35)*w,-d*.5-.245,.98,.58,.73,0xc6c4bb,lift+.13,9);
        }
      }
      if (home && detailRandom() < .48) {
        detail(.11*w,-d*.5-.72,(.28+.39*detailRandom())*w,1.75,.21,pick(tarp),-h+3);
      }
    }
    if (home && detailRandom() < .158) {
      const clay = pick(tile);
      part(x,top-.04,z,w+.64,1.4+detailRandom()*1.7,d+.64,angle,7,clay,clay,roofs);
      return;
    }
    if (z > 2450) return;
    const lip = home ? .29 : .65;
    for (const side of [-1,1]) {
      detail(0,side*(.5*d-lip/2),w,lip,lip*1.54,color);
      detail(side*(.5*w-lip/2),0,lip,d-2*lip,lip*1.54,color);
    }
    const setback = !home && type !== FLATS && h > 30 ? detailRandom() : -1;
    if (setback >= 0) {
      if (type === GLASS || type === FIN) {
        const spacing = type === FIN ? 4.3+detailRandom()*3 : 7+detailRandom()*11;
        for (let dx = -w/2; dx < w*.5; dx += spacing) {
          detail(dx,-d*.5,1.1,1.38,h+1.4,type === FIN ? 0xd7d2c6 : 0x566575,-h);
        }
      }
      if ((type === OFFICE && setback < .41) || (type === GLASS && setback > .75)) {
        for (let i = 1; i < h/8; i++) detail(0,0,w+.78,d+.76,.48,0xbfb9ad,-8*i);
      }
      // Projecting cornices, a service riser on one end and a setback penthouse.
      detail(0,0,w+.8,d+.8,1.25,pick(business),-2.4);
      if (detailRandom() < .53) {
        const side = (detailRandom() < .5 ? -1 : 1)*w*.39;
        detail(side,-d*.5,w*.13,1.9,h+1,pick(business),-h);
      }
      if (setback < .36 && h > 56) {
        const upper = Math.floor((h*.12+detailRandom()*7)/3.86)*3.86;
        detail(.05*w,.02*d,.79*w,.78*d,upper,color,0,type);
        detail(.05*w,.02*d,.81*w,.8*d,.89,pick(business),upper);
        detail(.08*w,.04*d,.51*w,.43*d,3.4,0x84888a,upper+.89,FIN);
        return;
      }
      if (setback > .74) {
        detail(0,0,w*.86,d*.8,4,pick(business),0,OFFICE);
        detail(.1*w,.16*d,w*.36,d*.23,2.43,0x909392,4);
        return;
      }
    }
    const core = home ? Math.min(.37*w,2.35+detailRandom()*2.6) : Math.min(d*.44,w*.4);
    const cx = (detailRandom()-.5)*w*.43, cz = d*.16;
    let covered = false;
    const shed = home ? 1.77+1.12*detailRandom() : 3+detailRandom()*5;
    detail(cx,cz,core,core*.85,shed,home ? color : pick(business));
    if (home) {
      detail(cx,cz,core+.29,core*.85+.32,.17,detailRandom()<.48 ? pick(tarp) : pick(decks),shed);
      detail(cx-.15*core,cz-core*.425,.81,.13,shed*.84,0x54514c);
      if (detailRandom() < .32) {
        // Ribbed rooftop water tank with a short cylindrical lid.
        const wide = 1.19+detailRandom()*.68;
        const tint = pick([0xc1b9a5,0xab8a52,0x728681,0x90938f]);
        part(x+c*cx-s*cz,top+shed+.17,z+s*cx+c*cz,wide,wide*1.09,wide,angle,8,tint,tint,tanks);
      } else if (detailRandom() < .37) {
        covered = true;
        detail(-.23*w,-.23*d,.36*w,.23*d,1.1,pick(tarp));
      }
    } else {
      for (const side of [-1,1]) {
        const dx = side*.39*w;
        detail(dx,.34*d,1.66,1.48,3.86,0x818382);
        detail(dx,.34*d,1.86,1.68,.26,0xeeeeec,3.86);
      }
    }
    const count = home ? 1+Math.floor((covered ? 2 : 3)*detailRandom()) : 3+Math.floor(3*detailRandom());
    for (let i = 0; i < count; i++) {
      const span = (covered ? .33 : .68)*w/count;
      const size = Math.min(.91*span,(home ? 1 : 2.6)*(.65+.6*detailRandom()));
      detail((i+.5-count*.5)*span+(covered ? .22*w : 0),-d*(.18+.13*detailRandom()),size,size*.9,size*.8,
        pick([0x626b72,0xd8d5cb,0xe0dfda,0x748992]),0,9);
    }
    if (detailRandom() < .43) {
      const mast = 2+4*detailRandom();
      detail(-.34*w,.34*d,.12,.12,mast,0x555d62);
      detail(-.34*w,.34*d,1.64,.08,.13,0x56585a,mast-.35);
    }
  }

  // Street frontages of the central business district. Irregular setbacks
  // leave glimpses of the intervening streets and the ridge between towers.
  // x, z, frontage, depth, height, bearing, facade, cladding
  const towers = [
    [-360,1131,35,25,56,.23,FIN,0xc6a88c],[-283,1132,43,31,65,-.14,OFFICE,0xc3b6ae],
    [-203,1086,24,24,40,-.33,OFFICE,0xe6d5ad],[-169,1120,30,26,74,.56,GLASS,0x728792],
    [-108,1100,39,30,72,-.17,OFFICE,0xc2c8bc],[-55,1130,53,32,28,.16,OFFICE,0xbdc1ba],
    [6,1100,36,31,55,-.041,GLASS,0x183549],[55,1136,24,28,39,.28,OFFICE,0xd9cfc5],
    [102,1125,21,23,46,-.42,OFFICE,0xefe7d9],[182,1134,35,29,29,-.31,OFFICE,0xe6ddd4],
    [308,1120,32,28,45,.26,FIN,0xe1d7c9],
    [-410,1510,31,45,112,.37,FIN,0xbab8bf],[-342,1520,56,46,91,-.06,FIN,0xcfcac5],
    [-286,1480,50,33,57,-.11,OFFICE,0xc4c4bd],[-233,1505,31,38,78,-.32,FIN,0xf5f3e9],
    [-158,1470,33,39,75,.48,GLASS,0x3f576a],[-80,1485,43,32,96,.19,GLASS,0x436478],
    [0,1500,41,33,50,-.16,GLASS,0x2970a0],[74,1500,29,30,65,.1,OFFICE,0xc1c4ce],
    [168,1490,56,45,99,.574,GLASS,0x363a49],[233,1530,42,46,62,.06,OFFICE,0xc4b8a0],
    [294,1530,36,30,75,-.09,FIN,0xc5c4bd],[364,1480,53,34,117,.21,OFFICE,0x896f71],
    [453,1510,38,31,60,-.45,FIN,0xecebe4],
  ] as const;
  for (const [x,z,w,d,h,a,type,color] of towers) building(x,z,w,d,h,a,type,color);
  for (let row = 0; row < 16; row++) {
    const z = 1213+row*124;
    if (Math.abs(z-1500) < 91) continue;
    for (let x = -z*.56; x < z*.56;) {
      const w = 24+39*random(), d = 21+random()*35;
      const cluster = district(x/319,z/332);
      const high = row >= 4 && random() < .11+.26*cluster;
      const h = (high ? 50+random()*68 : 11+random()*(row ? 53 : 29))
        * (row > 7 ? .54 : 1) * (.55+.57*cluster);
      const style = random() < .39 ? GLASS : random() < .48 ? FIN : OFFICE;
      building(x+w/2,z+28*(random()-.5),w,d,h,.75*(random()-.5),style,pick(style === GLASS ? curtain : business));
      x += w+10+23*random();
    }
  }
  // Outlying apartment districts through the gaps either side of the hill.
  // Different neighbourhoods share a street bearing and typical height,
  // with a few skyline accents and open strips between housing estates.
  for (let row = 0; row < 10; row++) {
    const z = 3810 + 581*row;
    for (let x = -.53*z; x < z*.53;) {
      const spread = district(x/494,z/684);
      const size = 2+Math.floor(random()*7), bearing = random()-.5;
      const base = 26+68*spread+random()*19;
      const accent = row > 2 && spread > .44 && random() < .23;
      const pitch = 52+25*random();
      for (let j = 0; j < size; j++, x+=pitch) {
        if ((Math.abs(x)<1430 && z<5680) || random() > .43+.68*spread) continue;
        const h = base*(.52+random()*.69) + (accent ? 69+random()*55 : 0);
        const front = z+random()*78+bearing*j*pitch;
        const w = 21+random()*22, d = 25+random()*21;
        part(x,-4,front,w,h,d,bearing,accent ? GLASS : FLATS,pick(accent ? curtain : plaster));
        if (accent) part(x,h-4,front,w*.61,7+14*random(),d*.69,bearing,OFFICE,pick(business));
      }
      x += 48+random()*238;
    }
  }

  // Apartments along the two sides, with narrow alley lots in between.
  const apartments = [
    [-170,585,31,24,32,.23],[-127,619,29,21,39,-.22],[-89,650,23,20,36,-.21],
    [-191,679,36,23,28,.28],[-143,694,31,26,30,.32],[-104,719,24,24,25,-.05],
    [194,695,27,16,41,.45],[232,702,29,19,38,.35],[270,719,27,18,35,.41],
    [228,799,24,22,34,.52],[266,808,25,21,43,.48],[305,812,26,24,39,.45],
  ] as const;
  // The lot includes the gaps for stairwells, balconies and access.
  for (const [x,z,w,d,h,a] of apartments) building(x,z,w-4,d-2,h,a,FLATS,pick(plaster));

  for (let row = 0; row < 37; row++) {
    const z0 = 378 + row*18.1;
    for (let x0 = -z0*.53; x0 < z0*.53;) {
      const step = 11+random()*10.5;
      const x = x0+step/2, z = z0+2.8*(random()-.5)+6*Math.sin(x0/54+row*.18);
      x0 += step + (random() < .14 ? 4.3 : 0);
      const distance = pathDistance(x,z);
      if (apartments.some(([ax,az,w,d]) => Math.abs(x-ax) < .5*w+9 && Math.abs(z-az)<.5*d+10)) continue;
      if ((distance > -38 && distance < 27) || park(x,z) > .3 || random() < .061) {
        if (distance > -8 && distance < 6) continue;
        const count = 3+Math.floor(8*random());
        for (let i = 0; i < count; i++) {
          const tx = x+16*(random()-.5), tz = z+17*(random()-.5);
          const side = pathDistance(tx,tz);
          if (side < -7 || side > 6) {
            // Keep the trees on the reserved side of the walk, inside
            // their own plot even when the next roof overhangs the alley.
            tree(x+.59*(tx-x),z+.76*(tz-z),side < 0 ? 4+random()*12 : 3+random()*7);
          }
        }
        continue;
      }
      const density = district(x/69,z/92);
      const floors = 1+Math.floor((.22+.78*random()**1.7)*(z > 848 ? 5.7 : 2.83+2.6*density));
      const h = floors*3.03+random()*.83;
      const angle = .28*Math.sin(x*.023+z*.033)+.18*(random()-.5);
      const width = step-2.34-random()*1.35, depth = 9.3+random()*3.1;
      building(x,z,width,depth,h,angle,h>17?OFFICE:HOUSE,pick(paint));
      if (random() < .43) {
        const verge = depth/2+1.65;
        tree(x+Math.sin(angle)*verge,z-Math.cos(angle)*verge,4+random()*9);
      }
      if (row%2 === 1) {
        const base = street(x+3,z-8.2);
        part(x+3,base-.5,z-8.2,.14,5.5,.14,0,0,0x343b49);
        part(x+3,base+5,z-8.2,.68,.46,.68,0,6,0xffdf9a);
      }
    }
  }
  // Smaller shops fill the frontage between the towers and office courts.
  for (const [row,z] of [1058,1167,1274,1426,1582,1642].entries()) {
    const reach = (1050+row*125)*.51;
    for (let x = -reach; x < reach; x += 23+random()*15) {
      const h = 10+random()*20;
      building(x,z+(random()-.5)*6,14+random()*8,14+random()*6,h,.53*(random()-.5),h < 17 ? HOUSE : OFFICE,pick(paint));
    }
  }
  // Saplings in the verge at the foot of the stonework.
  for (let i = 0; i < 2960; i++) {
    const x = random()*400-145, z = 430+random()*478;
    const distance = pathDistance(x,z);
    if (distance > 2 && distance < 16) tree(x,z,1.52+4.15*random());
  }
  // Clumps break up the ridgeline and track secondary ridges down to
  // the lower forest, with the broadcasting station clearing at the top.
  for (let i = 0; i < 490; i++) {
    const cx = random()*2140-1140, cz = 3750+random()*889;
    const size = 6+random()*6;
    const tint = random();
    for (let j = 0; j < 9; j++) {
      const x = cx+(random()-.5)*57, z = cz+(random()-.5)*61;
      const y = hill(x,z);
      if (y < 42 || Math.hypot(x-SUMMIT[0],z-SUMMIT[1]) < 34) continue;
      trees.push(x,y-3,z,size+random()*5,random(),random(),.16+.53*tint+.31*random(),random()*.95);
    }
  }
  return { blocks: new Float32Array(blocks), glass: new Float32Array(glass), roofs: new Float32Array(roofs),
    tanks: new Float32Array(tanks), trees: new Float32Array(trees) };
}

// The three short shoulders on the lid project to fractions of a pixel.
// Keep the full circumference and a shallow cap in the camera mesh.
export function waterTank(compact = false) {
  const vertices: number[] = [], indices: number[] = [];
  const profile = compact ? [[0,.5],[.9,.5],[1,0]] as const
    : [[0,.44],[.06,.5],[.86,.5],[.92,.43],[.95,.22],[1,.22],[1,0]] as const;
  for (const [height,radius] of profile) {
    for (let i = 0; i <= 10; i++) {
      const x = Math.cos(i*TAU/10), z = Math.sin(i*TAU/10);
      const k = vertices.length/6;
      vertices.push(x*radius,height,z*radius,x,height >= .92 ? 1.8 : 0,z);
      if (height && i) {
        indices.push(k-12,k-11,k-1);
        if (radius) indices.push(k-1,k-11,k);
      }
    }
  }
  return { vertices: new Float32Array(vertices), indices: new Uint16Array(indices) };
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
