"""Makes the small made-up terrain of the land light and the result the reference gives for it.

    python3 agents-plugin-tool/frontend/land-light-trial/fixture.py <main.rs> <output.json>

To remake the committed file, from the repository root on Linux (the reference is native Rust):

    mkdir -p <new folder>
    git archive 8fd106cd24:agents-plugin-tool/frontend/scratch-terrain sim | tar -x -C <new folder>
    python3 agents-plugin-tool/frontend/land-light-trial/fixture.py <new folder>/sim/main.rs \\
        agents-plugin-tool/frontend/src/scenery/earth/fixtures/land-light.json

Source revision: 8fd106cd24, scratch-terrain/sim/main.rs, light_step().
Needs rustc (or $RUSTC), no crates.

light_step() has its grid sizes fixed in the code, so a temporary copy of main.rs is compiled in
which only those are changed: levels 0 and 1 (one constant pair), level 2 and level 3. Spacings,
origins and all arithmetic are the reference's own.

The output is {sun, yaw, snowy, levels}, levels in the reference's order 0..3, each
{nx, ny, dx, u0, v0, kept, use, expected}. The three arrays are base64:
  kept      nx * ny heights, little-endian u16, (metres + 3000) * 8
  use       nx * ny weights, u8; empty for levels 0 and 1
  expected  (nx / 2) * (ny / 2) light cells of 5 bytes: bounce r, g, b, open sky, sun shadow
"""
import base64
import hashlib
import json
import os
import pathlib
import re
import struct
import subprocess
import sys
import tempfile

MAIN_SHA256 = '3f303df870b68c02e0539bdaa0826ec4c14650fbf3e838a8c3bf7e900d93e939'
# (grid size in the reference, size here)
PATCH = (('nx: 768, ny: 416', (16, 12)), ('nx: 1536, ny: 832', (32, 24)), ('nx: 2304, ny: 1248', (48, 36)))
SIZES = ((16, 12), (16, 12), (32, 24), (48, 36))
DX, U0, V0 = 64.0, -512.0, -128.0  # level 0; the others follow as in light_step()
SUN = (-0.62, 0.33, -0.71)  # about 19 degrees high
YAW, SNOWY, DIRS = 0.5, 180.0, 16


def stop(why):
    sys.exit(f'fixture: {why}')


def patched(main):
    """main.rs with the grid sizes of light_step() changed; each place must be unambiguous."""
    raw = main.read_bytes()
    if hashlib.sha256(raw).hexdigest() != MAIN_SHA256:
        stop(f'{main} is not the reference main.rs of 8fd106cd24')
    src = raw.decode()
    start, end = src.find('\nfn light_step('), src.find('\nfn main() {')
    if not 0 <= start < end:
        stop('light_step() not found')
    body = src[start:end]
    for old, (nx, ny) in PATCH:
        if src.count(old) != 1 or body.count(old) != 1:
            stop(f'{old!r} does not occur exactly once, in light_step()')
        body = body.replace(old, f'nx: {nx}, ny: {ny}')
    return src[:start] + body + src[end:]


def height(u, v):
    """Metres of the made-up world. Every level samples it, so the levels agree.

    Polynomial bumps with an end, so that the ground between them is exactly 0.
    """
    def bump(r2):
        return max(0.0, 1.0 - r2) ** 2

    ridge = 170.0 * bump(((u + 90.0 - 0.3 * (v - 100.0)) / 80.0) ** 2) * bump(((v - 110.0) / 260.0) ** 2)
    hill = 120.0 * bump(((u - 85.0) ** 2 + (v - 175.0) ** 2) / 100.0 ** 2)
    peak = 310.0 * bump(((u + 370.0) ** 2 + (v - 300.0) ** 2) / 230.0 ** 2)
    river = -48.0 * bump(((v - 30.0 - 0.25 * u) / 55.0) ** 2)
    return ridge + hill + peak + river


def weight(level, u, v):
    """Use weights: full (hides the coarser level under it), partial and unused."""
    if level == 2:
        return 0 if u > 160.0 else 128 if u > 96.0 else 64 if v > 264.0 else 255
    if abs(u) < 100.0 and v < 170.0:
        return 255
    return 100 if abs(u) < 150.0 and v < 200.0 else 0


def terrain():
    g32 = (DX / 2, U0 / 2, V0 / 2)
    places = ((DX, U0, V0), g32, (DX / 4, g32[1], g32[2]), (DX / 8, g32[1] * 0.75, g32[2] * 0.75))
    levels = []
    for l, ((nx, ny), (dx, u0, v0)) in enumerate(zip(SIZES, places)):
        cells = [(u0 + (i + 0.5) * dx, v0 + (j + 0.5) * dx) for j in range(ny) for i in range(nx)]
        kept = [int((height(u, v) + 3000.0) * 8.0 + 0.5) for u, v in cells]
        use = bytes(weight(l, u, v) for u, v in cells) if l > 1 else b''
        levels.append({'nx': nx, 'ny': ny, 'dx': dx, 'u0': u0, 'v0': v0,
                       'kept': struct.pack(f'<{len(kept)}H', *kept), 'use': use})
    return levels


def reference(program, levels, work):
    """Compiles the copy, runs light_step() on the terrain and puts hl*.bin into the levels."""
    (work / 'main.rs').write_text(program)
    place = work / 'place'
    place.mkdir()
    meta = {'dx': DX, 'u0': U0, 'v0': V0, 'yaw': YAW, 'snowy': SNOWY}
    (place / 'meta.txt').write_text(''.join(f'{k} {v}\n' for k, v in meta.items()))
    for l, level in enumerate(levels):
        (place / f'kept{l}.u16').write_bytes(level['kept'])
        if level['use']:
            (place / f'use{l}.u8').write_bytes(level['use'])
    binary = work / 'terrain-sim'
    rustc = [os.environ.get('RUSTC', 'rustc'), '--edition', '2021', '-C', 'opt-level=3']
    if subprocess.run([*rustc, '-o', binary, work / 'main.rs']).returncode:
        stop('rustc failed')
    run = subprocess.run([binary, place, *map(str, SUN), 'light=1', f'dirs={DIRS}', f'snowy={SNOWY}'],
                         env={**os.environ, 'THREADS': '1'}, stderr=subprocess.PIPE, text=True)
    sys.stderr.write(run.stderr)
    if run.returncode:
        stop(f'the reference ended with {run.returncode}')
    for l, level in enumerate(levels):
        level['expected'] = (place / f'hl{l}.bin').read_bytes()
        if len(level['expected']) != level['nx'] // 2 * (level['ny'] // 2) * 5:
            stop(f'hl{l}.bin has the wrong size')
    return run.stderr


def check(levels, log):
    """A terrain that no longer exercises the reference must not become the expected result."""
    heights = [q for level in levels for (q,) in struct.iter_unpack('<H', level['kept'])]
    if not (min(heights) < 24000 < max(heights) and 24000 in heights):
        stop('heights lack negative, zero or positive metres')
    for level in levels[2:]:
        use = set(level['use'])
        if not ({0, 255} < use and any(0 < w < 255 for w in use)):
            stop('use weights lack unused, partial or full cells')
    counts = re.search(r'light cells: sun \[([\d, ]+)\].*?sky and bounce \[([\d, ]+)\]', log)
    if not counts:
        stop('the reference did not report its cell counts')
    sun, sky = ([int(n) for n in group.split(',')] for group in counts.groups())
    if not (sun[1] > sky[1] > 0 and sun[2] > sky[2] > 0):
        stop('levels 1 and 2 need both hidden and visible cells')
    for l, level in enumerate(levels):
        e = level['expected']
        shadow, sky_open = e[4::5], e[3::5]
        if not (min(shadow) < 64 and max(shadow) > 192):
            stop(f'level {l}: no contrast of sun and shadow')
        if len(set(sky_open)) < 3 or not any(e[0::5] + e[1::5] + e[2::5]):
            stop(f'level {l}: flat open sky or no bounce light')


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    source, out = (pathlib.Path(a).resolve() for a in sys.argv[1:])
    program, levels = patched(source), terrain()
    with tempfile.TemporaryDirectory(prefix='land-light-fixture-') as tmp:
        check(levels, reference(program, levels, pathlib.Path(tmp)))
    for level in levels:
        for name in ('kept', 'use', 'expected'):
            level[name] = base64.b64encode(level[name]).decode()
    text = json.dumps({'sun': SUN, 'yaw': YAW, 'snowy': SNOWY, 'levels': levels}, separators=(',', ':')) + '\n'
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(text)
    print(f'{hashlib.sha256(text.encode()).hexdigest()}  {out.name}  {len(text)} bytes')


if __name__ == '__main__':
    main()
