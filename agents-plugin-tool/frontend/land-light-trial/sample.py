"""Samples one real place onto the four grids that the reference light_step() reads.

    python3 agents-plugin-tool/frontend/land-light-trial/sample.py <main.rs> <realin/PLACE> <output folder>

<main.rs>  sim/main.rs of the reference, for example from
           git archive 8fd106cd24:agents-plugin-tool/frontend/scratch-terrain sim | tar -x
<PLACE>    folder written by real/prep.mjs: meta.txt, d0..3.f32, w0..3.u8
<output>   new or existing folder: kept0..3.u16, use2/3.u8, meta.txt

Needs rustc (or $RUSTC). $THREADS limits the threads. All arithmetic is cut out of the pinned
main.rs, so grids, sampling, visibility, weights and coding are the reference's own, in f32:

  height   bilinear in the finest of d3, d2, d1, d0 that holds the cell centre inside its
           one-cell margin; water from the same grid. A cell that no grid holds is an error.
  kept     (height - (1 - water) * r^2 / (2 * curve) + 3000) * 8, rounded. d* already has the
           curvature of the Earth; this is only the rest that finish() takes off.
  use      weight() with seen() on the sampled 32 m heights, before rounding.
  origin   u0 -24576, v0 -2048 at 64 m; half of both at 32 and 16 m; 0.375 of both at 8 m.
"""
import hashlib
import math
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile

MAIN_SHA256 = '3f303df870b68c02e0539bdaa0826ec4c14650fbf3e838a8c3bf7e900d93e939'
ORIGIN = {'dx': '64', 'u0': '-24576', 'v0': '-2048'}  # rings.sh:4
KEPT = ('yaw', 'snowy', 'eyeY', 'curve')
CELLS = (768 * 416, 768 * 416, 1536 * 832, 2304 * 1248)

DRIVER = r'''
#![allow(dead_code)]
use std::collections::HashMap;
use std::fs;
@KIT@
@SMOOTH@
@FILES@
@SEEN@
fn fail(why: String) -> ! { eprintln!("sample: {why}"); std::process::exit(1) }
fn meta_of(dir: &str) -> HashMap<String, f64> {
    @META@
    meta
}
fn main() {
    let args: Vec<String> = std::env::args().collect(); let (dir, to) = (&args[1], &args[2]);
    let (meta, target) = (meta_of(dir), meta_of(to));
    // desk10.sh:6, and the default of seen() for tiles
    let opt = |k: &str, d: f32| -> f32 { match k { "a8" => 0.84, "r16" => 11000.0, "r8" => 8500.0, "spare" => 45.0, _ => d } };
    let src: Vec<(Grid, Vec<f32>, Vec<f32>)> = (0..4).map(|l| {
        @SOURCE@
        if h.len() != g.len() || wet.len() != g.len() || h.iter().any(|x| !x.is_finite()) { fail(format!("bad heights or water in grid {l}")) }
        (g, h, wet)
    }).collect();
    let (g32, gs) = { let meta = &target; @TARGET@ (g32, gs) };
    let all: Vec<(Vec<f32>, Vec<f32>)> = gs.iter().enumerate().map(|(l, g)| {
        let mut o = vec![[f32::NAN; 2]; g.len()];
        rows(&mut o, g.nx, |j, row| for (i, e) in row.iter_mut().enumerate() { let (u, v) = g.uv(i, j);
            if let Some((s, h, wet)) = src.iter().rev().find(|s| s.0.inside(u, v)) { *e = [s.bilinear(h, u, v), s.bilinear(wet, u, v)] } });
        let bad = o.iter().filter(|e| !e[0].is_finite() || !e[1].is_finite()).count();
        if bad > 0 { fail(format!("level {l}: {bad} cells without a height")) }
        (o.iter().map(|e| e[0]).collect(), o.iter().map(|e| e[1]).collect())
    }).collect();
    let look = seen(&g32, &all[1].0, meta["eyeY"] as f32, meta["curve"] as f32, opt("spare", 45.0));
    @LIMITS@
    @WEIGHT@
    let (dir, cv) = (to, meta["curve"] as f32);
    for (l, sg) in gs.iter().enumerate() {
        let (a, wet) = ([&all[l].0], &all[l].1); let mut x = vec![0f32; sg.len()];
        rows(&mut x, sg.nx, |j, row| for (i, e) in row.iter_mut().enumerate() { let (u, v) = sg.uv(i, j); *e = @CODE@ });
        if x.iter().any(|x| !(0.0..65536.0).contains(x)) { fail(format!("level {l}: a height does not fit 16 bits")) }
        let q: Vec<u16> = x.iter().map(|&x| x as u16).collect(); write(&format!("{dir}/kept{l}.u16"), &q);
        @USE@
    }
}
'''


def stop(why):
    sys.exit(f'sample: {why}')


def driver(main):
    """The driver with the parts of main.rs in place; every mark must occur exactly once."""
    raw = main.read_bytes()
    if hashlib.sha256(raw).hexdigest() != MAIN_SHA256:
        stop(f'{main} is not the reference main.rs of 8fd106cd24')
    src = raw.decode()

    def once(text, mark):
        if text.count(mark) != 1:
            stop(f'{text.count(mark)} matches instead of 1 for {mark!r}')
        return text.index(mark)

    def cut(a, b):
        start, end = once(src, a), once(src, b)
        if end <= start:
            stop(f'{b!r} comes before {a!r}')
        return src[start:end]

    code = cut('(a[0][j * sg.nx + i]', ') as u16 }); write(&format!("{dir}/kept{l}.u16"), &q);')
    water = 'wg.bilinear(w, u, v)'
    once(code, water)
    parts = {
        'KIT': cut('fn threads()', 'fn hash(mut'),  # threads, rows, Grid
        'SMOOTH': cut('fn smooth(', '\nstruct World {'),
        'FILES': cut('fn write<T>', 'fn half('),
        'SEEN': cut('/// Weight per cell: 1 where', 'struct Level {'),
        'META': cut('let meta: HashMap<String, f64> =', '\n    if opt("light", 0.0) > 0.0'),
        'SOURCE': cut('let dx = meta[&format!("dx{l}")] as f32;', ' let area = route(&g, &h, &wet, &[], 5).area;'),
        'TARGET': cut('let b0 = meta["dx"] as f32;', '\n    let lv: Vec<Lv>'),
        'LIMITS': cut('let a8 = opt("a8"', ' let mut look: Vec<f32> = vec![];'),
        'WEIGHT': cut('let weight = |l: usize, u: f32, v: f32| -> f32 {', '\n        let mut stores: Vec<Store>'),
        'CODE': code.replace(water, 'wet[j * sg.nx + i]'),
        'USE': cut('if l > 1 { let mut m = vec![0u8; sg.len()];', ' }\n            let a = if halved'),
    }
    out = DRIVER
    for name, text in parts.items():
        once(out, f'@{name}@')
        out = out.replace(f'@{name}@', text)
    return out


def read_meta(place):
    """The values of meta.txt as written there, after a check of all that the sampling needs."""
    meta = dict(line.split(' ', 1) for line in (place / 'meta.txt').read_text().splitlines() if ' ' in line)
    for key in ('nx', 'ny', *KEPT, *(f'{k}{l}' for k in ('dx', 'v0') for l in range(4))):
        try:
            good = math.isfinite(float(meta[key]))
        except (KeyError, ValueError):
            good = False
        if not good:
            stop(f'meta.txt has no number for {key}')
    if float(meta['curve']) <= 0:
        stop('curve in meta.txt is not positive')
    cells = int(meta['nx']) * int(meta['ny'])
    for l in range(4):
        for name, size in ((f'd{l}.f32', cells * 4), (f'w{l}.u8', cells)):
            if not (place / name).is_file() or (place / name).stat().st_size != size:
                stop(f'{name} is missing or not {size} bytes')
    return meta


def main():
    if len(sys.argv) != 4:
        sys.exit(__doc__)
    source, place, out = (pathlib.Path(a).resolve() for a in sys.argv[1:])
    if out == place:
        stop('the output folder is the input folder')
    program, meta = driver(source), read_meta(place)
    with tempfile.TemporaryDirectory(prefix='land-light-') as tmp:
        work, new = pathlib.Path(tmp), pathlib.Path(tmp) / 'out'
        new.mkdir()
        lines = {**ORIGIN, **{key: meta[key] for key in KEPT}}
        (new / 'meta.txt').write_text(''.join(f'{k} {v}\n' for k, v in lines.items()))
        (work / 'sampler.rs').write_text(program)
        rustc = [os.environ.get('RUSTC', 'rustc'), '--edition', '2021', '-C', 'opt-level=3']
        for command in ([*rustc, '-o', work / 'sampler', work / 'sampler.rs'], [work / 'sampler', place, new]):
            code = subprocess.run(command).returncode
            if code:
                stop(f'{pathlib.Path(command[0]).name} ended with {code}')
        sizes = {'meta.txt': None, **{f'kept{l}.u16': CELLS[l] * 2 for l in range(4)}, **{f'use{l}.u8': CELLS[l] for l in (2, 3)}}
        for name, size in sizes.items():
            if size is not None and (new / name).stat().st_size != size:
                stop(f'{name} is not {size} bytes')
        # Nothing reaches the output folder before everything is made.
        out.mkdir(parents=True, exist_ok=True)
        for name in sizes:
            shutil.copyfile(new / name, out / name)
            print(f'{hashlib.sha256((out / name).read_bytes()).hexdigest()}  {name}')


if __name__ == '__main__':
    main()
